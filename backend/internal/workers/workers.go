// Package workers runs the backend's periodic housekeeping jobs.
package workers

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"backend/internal/appconfig"
	"backend/internal/db/sqlc"
	"backend/internal/metrics"
)

type periodicJob struct {
	name     string
	interval time.Duration
	run      func(context.Context) error
}

type HubSignupRecovery interface {
	Recover(context.Context) (int, error)
}

type HubEmailChangeRecovery interface {
	Recover(context.Context) (int, error)
}

// FederationCommandRecovery re-drives pending cross-tenant commands of every
// kind.
type FederationCommandRecovery interface {
	Recover(context.Context) (int, error)
}

// FederationEventDelivery drains this tenant's outbox of events for every
// destination principal, remote or local, until a batch is not full.
// Concurrent calls claim disjoint events.
type FederationEventDelivery interface {
	Deliver(context.Context) (int, error)
}

// Worker owns the dependencies and periodic jobs for the worker process.
type Worker struct {
	queries                           sqlc.Querier
	write                             shardWrite[sqlc.Querier]
	hubEmailQueries                   hubEmailQueries
	hubEmailWrite                     shardWrite[hubEmailQueries]
	hubEmailDelivery                  *HubEmailDelivery
	hubSignupRecovery                 HubSignupRecovery
	hubEmailChangeRecovery            HubEmailChangeRecovery
	reconcileHubEmailChangeTimer      time.Duration
	federationCommandTimer            time.Duration
	federationCommands                FederationCommandRecovery
	withdrawals                       CommandSender
	withdrawSuspendedTimer            time.Duration
	federationEventTimer              time.Duration
	federationEventConcurrency        int
	federationEvents                  FederationEventDelivery
	ensurePartitionsTimer             time.Duration
	retention                         appconfig.Retention
	retentionDB                       *pgxpool.Pool
	pictureQueries                    pictureDeletionQueries
	pictureWrite                      shardWrite[pictureDeletionQueries]
	pictureStore                      PictureStore
	logoStore                         LogoStore
	logoQueries                       logoDeletionQueries
	logoWrite                         shardWrite[logoDeletionQueries]
	articleImageStore                 ArticleImageStore
	articleImageQueries               articleImageDeletionQueries
	articleImageWrite                 shardWrite[articleImageDeletionQueries]
	offerLetterStore                  OfferLetterStore
	offerLetterQueries                offerLetterDeletionQueries
	offerLetterWrite                  shardWrite[offerLetterDeletionQueries]
	offerExpiryDB                     *pgxpool.Pool
	applicationDB                     *pgxpool.Pool
	pictureDeletionInterval           time.Duration
	aliasReleaseQueries               aliasReleaseQueries
	aliasReleaseWrite                 shardWrite[aliasReleaseQueries]
	aliasReleaseDirectory             AliasReleaseDirectory
	aliasReleaseInterval              time.Duration
	aliasChangeDB                     *pgxpool.Pool
	aliasChangeQueries                aliasChangeQueries
	aliasChangeWrite                  shardWrite[aliasChangeQueries]
	subscriptionTransactions          subscriptionTransactions
	hubSubscriptionNow                func() time.Time
	subscriptionExpiryQueries         subscriptionExpiryQueries
	subscriptionExpiryWrite           shardWrite[subscriptionExpiryQueries]
	openingExpiryQueries              openingExpiryQueries
	openingExpiryWrite                shardWrite[openingExpiryQueries]
	engagementExpiryDB                *pgxpool.Pool
	contactRetentionDB                *pgxpool.Pool
	chatRequestExpiryDB               *pgxpool.Pool
	hubPostDB                         *pgxpool.Pool
	fanOutBudget                      time.Duration
	timelineReaderPage                int
	countBudget                       time.Duration
	orgQueries                        orgEmailQueries
	orgWrite                          shardWrite[orgEmailQueries]
	orgs                              *orgJobs
	orgAI                             *orgAIJobs
	hubSubscriptionExpiryNow          func() time.Time
	log                               *slog.Logger
	tenantID                          string
	retryBackoffLimit                 time.Duration
	deletedPartyConversationRetention time.Duration
	jobs                              []periodicJob
}

func New(
	db *pgxpool.Pool,
	log *slog.Logger,
	tenantID string,
	config appconfig.Workers,
	marketplace appconfig.Marketplace,
	retention appconfig.Retention,
	hubEmailDelivery *HubEmailDelivery,
	hubSignupRecovery HubSignupRecovery,
	hubEmailChangeRecovery HubEmailChangeRecovery,
) *Worker {
	queries := sqlc.New(db)
	w := &Worker{
		queries:                           queries,
		write:                             poolWrite[sqlc.Querier](db),
		hubEmailQueries:                   queries,
		hubEmailWrite:                     poolWrite[hubEmailQueries](db),
		log:                               log,
		tenantID:                          tenantID,
		retryBackoffLimit:                 config.RetryBackoffLimit,
		deletedPartyConversationRetention: marketplace.DeletedPartyConversationRetention,
		subscriptionTransactions:          poolSubscriptionTransactions{db: db},
		hubSignupRecovery:                 hubSignupRecovery,
		hubEmailChangeRecovery:            hubEmailChangeRecovery,
		reconcileHubEmailChangeTimer:      config.ReconcileHubEmailChangeTimer,
		federationCommandTimer:            config.DriveFederationCommandsTimer,
		withdrawSuspendedTimer:            config.WithdrawSuspendedApplicationsTimer,
		federationEventTimer:              config.DeliverFederationEventsTimer,
		federationEventConcurrency:        config.DeliverFederationEventsConcurrency,
		ensurePartitionsTimer:             config.EnsurePartitionsTimer,
		retention:                         retention,
		retentionDB:                       db,
		pictureQueries:                    queries,
		pictureWrite:                      poolWrite[pictureDeletionQueries](db),
		logoQueries:                       queries,
		logoWrite:                         poolWrite[logoDeletionQueries](db),
		articleImageQueries:               queries,
		articleImageWrite:                 poolWrite[articleImageDeletionQueries](db),
		offerLetterQueries:                queries,
		offerLetterWrite:                  poolWrite[offerLetterDeletionQueries](db),
		offerExpiryDB:                     db,
		applicationDB:                     db,
		pictureDeletionInterval:           config.PruneEphemeralDataTimer,
		aliasReleaseQueries:               queries,
		aliasReleaseWrite:                 poolWrite[aliasReleaseQueries](db),
		aliasReleaseInterval:              config.ReconcileHubSignupTimer,
		aliasChangeDB:                     db,
		aliasChangeQueries:                queries,
		aliasChangeWrite:                  poolWrite[aliasChangeQueries](db),
		subscriptionExpiryQueries:         queries,
		subscriptionExpiryWrite:           poolWrite[subscriptionExpiryQueries](db),
		openingExpiryQueries:              queries,
		openingExpiryWrite:                poolWrite[openingExpiryQueries](db),
		engagementExpiryDB:                db,
		contactRetentionDB:                db,
		chatRequestExpiryDB:               db,
		hubPostDB:                         db,
		fanOutBudget:                      fanOutBudget(config.FanOutHubPostsTimer),
		countBudget:                       fanOutBudget(config.ApplyHubCountsTimer),
		orgQueries:                        queries,
		orgWrite:                          poolWrite[orgEmailQueries](db),
	}
	w.jobs = []periodicJob{
		{
			name:     "prune-admin-sessions",
			interval: config.PruneAdminSessionsTimer,
			run:      w.pruneAdminSessions,
		},
		{
			name:     "prune-admin-ephemeral-data",
			interval: config.PruneEphemeralDataTimer,
			run:      w.pruneAdminEphemeralData,
		},
		{
			name:     "prune-idempotency",
			interval: config.PruneEphemeralDataTimer,
			run:      w.pruneIdempotency,
		},
		{
			name:     "advance-hub-subscriptions",
			interval: config.AdvanceHubSubscriptionsTimer,
			run:      w.advanceHubSubscriptions,
		},
		{
			name:     "expire-org-openings",
			interval: config.ExpireOrgOpeningsTimer,
			run:      w.expireOrgOpenings,
		},
		{
			name:     "expire-org-engagements",
			interval: config.ExpireOrgEngagementsTimer,
			run:      w.expireOrgEngagements,
		},
		{
			name:     "expire-application-offers",
			interval: config.ExpireApplicationOffersTimer,
			run:      w.expireApplicationOffers,
		},
		{
			name:     "retain-applications",
			interval: config.RetainApplicationsTimer,
			run:      w.retainApplications,
		},
		{
			name:     "retain-org-contacts",
			interval: config.RetainOrgContactsTimer,
			run:      w.retainOrgContacts,
		},
		{
			name:     "expire-chat-requests",
			interval: config.ExpireChatRequestsTimer,
			run:      w.expireChatRequests,
		},
		{
			name:     "refresh-hub-applications",
			interval: config.RefreshHubApplicationsTimer,
			run:      w.refreshHubApplications,
		},
		{
			name:     "reap-hub-pending-replies",
			interval: config.ReapHubPendingRepliesTimer,
			run:      w.reapHubPendingReplies,
		},
		{
			name:     "reap-hub-pending-follows",
			interval: config.ReapHubPendingFollowsTimer,
			run:      w.reapHubPendingFollows,
		},
		{
			name:     "clean-removed-hub-posts",
			interval: config.CleanRemovedHubPostsTimer,
			run:      w.cleanRemovedHubPosts,
		},
		{
			name:     "purge-hub-posts",
			interval: config.PurgeHubPostsTimer,
			run:      w.purgeHubPosts,
		},
		{
			name:     "fan-out-hub-posts",
			interval: config.FanOutHubPostsTimer,
			run:      w.fanOutHubPosts,
		},
		{
			name:     "apply-hub-counts",
			interval: config.ApplyHubCountsTimer,
			run:      w.applyHubCounts,
		},
		{
			name:     "trim-hub-timelines",
			interval: config.TrimHubTimelinesTimer,
			run:      w.trimHubTimelines,
		},
		{
			name:     "reap-hub-relationships",
			interval: config.ReapHubRelationshipsTimer,
			run:      w.reapHubRelationships,
		},
		{
			name:     "ensure-partitions",
			interval: config.EnsurePartitionsTimer,
			run:      w.ensurePartitions,
		},
		{
			name:     "drop-expired-partitions",
			interval: config.DropExpiredPartitionsTimer,
			run:      w.dropExpiredPartitions,
		},
		{
			name:     "prune-federation-history",
			interval: config.PruneFederationHistoryTimer,
			run:      w.pruneFederationHistory,
		},
		// A daily retention sweep, so it shares the cadence of the others.
		{
			name:     "purge-moderation-records",
			interval: config.DropExpiredPartitionsTimer,
			run:      w.purgeModerationRecords,
		},
	}
	if hubEmailDelivery != nil {
		w.hubEmailDelivery = hubEmailDelivery
		w.jobs = append(w.jobs, periodicJob{
			name:     "deliver-hub-email",
			interval: config.DeliverHubEmailTimer,
			run:      w.deliverHubEmail,
		})
		w.jobs = append(w.jobs, periodicJob{
			name:     "queue-hub-application-emails",
			interval: config.DeliverHubEmailTimer,
			run:      w.queueHubApplicationEmails,
		})
		w.jobs = append(w.jobs, periodicJob{
			name:     "queue-hub-message-emails",
			interval: config.DeliverHubEmailTimer,
			run:      w.queueHubMessageEmails,
		})
		// Shares the subscription advance job's cadence: both are periodic
		// Hub subscription bookkeeping, and this one also needs the outbox
		// encryption key that only arrives with hubEmailDelivery.
		w.jobs = append(w.jobs, periodicJob{
			name:     "warn-hub-subscription-expiry",
			interval: config.AdvanceHubSubscriptionsTimer,
			run:      w.warnHubSubscriptionExpiry,
		})
	}
	if hubSignupRecovery != nil {
		w.jobs = append(w.jobs, periodicJob{
			name: "reconcile-hub-signup", interval: config.ReconcileHubSignupTimer,
			run: w.reconcileHubSignup,
		})
	}
	if hubEmailChangeRecovery != nil {
		w.jobs = append(w.jobs, periodicJob{
			name:     "reconcile-hub-email-change",
			interval: w.reconcileHubEmailChangeTimer,
			run:      w.reconcileHubEmailChange,
		})
	}
	return w
}

func (w *Worker) EnablePictureDeletion(store PictureStore) {
	w.pictureStore = store
	w.jobs = append(w.jobs, periodicJob{
		name: "delete-hub-profile-pictures", interval: w.pictureDeletionInterval,
		run: w.deleteHubProfilePictures,
	})
}

func (w *Worker) EnableFederationCommands(recovery FederationCommandRecovery) {
	w.federationCommands = recovery
	w.jobs = append(w.jobs, periodicJob{
		name: "drive-federation-commands", interval: w.federationCommandTimer,
		run: w.driveFederationCommands,
	})
}

// EnableSuspendedWithdrawals runs the job that withdraws the Applications of
// suspended Hub users.
func (w *Worker) EnableSuspendedWithdrawals(sender CommandSender) {
	w.withdrawals = sender
	w.jobs = append(w.jobs, periodicJob{
		name:     "withdraw-suspended-applications",
		interval: w.withdrawSuspendedTimer,
		run:      w.withdrawSuspendedApplications,
	})
}

// EnableFederationEvents runs one delivery loop for each configured
// concurrent deliverer.
func (w *Worker) EnableFederationEvents(delivery FederationEventDelivery) {
	w.federationEvents = delivery
	for i := range w.federationEventConcurrency {
		name := "deliver-federation-events"
		if i > 0 {
			name = fmt.Sprintf("%s-%d", name, i+1)
		}
		w.jobs = append(w.jobs, periodicJob{
			name: name, interval: w.federationEventTimer,
			run: w.deliverFederationEvents,
		})
	}
}

func (w *Worker) EnableAliasOperations(directory AliasReleaseDirectory) {
	w.aliasReleaseDirectory = directory
	w.jobs = append(w.jobs, periodicJob{
		name: "release-hub-aliases", interval: w.aliasReleaseInterval,
		run: w.releaseDowngradedHubAliases,
	})
	w.jobs = append(w.jobs, periodicJob{
		name: "complete-hub-alias-changes", interval: w.aliasReleaseInterval,
		run: w.completeHubAliasChanges,
	})
}

// Run starts every job in its own goroutine and returns immediately. A slow or
// blocked job therefore cannot delay any other job.
func (w *Worker) Run(ctx context.Context) {
	for _, job := range w.jobs {
		go w.runPeriodicJob(ctx, job)
	}
}

func (w *Worker) runPeriodicJob(ctx context.Context, job periodicJob) {
	log := w.log.With("job", job.name)
	if job.interval <= 0 {
		log.Error(
			"invalid interval",
			"event", "worker_configuration_error",
			"interval", job.interval,
		)
		return
	}
	if w.retryBackoffLimit <= 0 {
		log.Error(
			"invalid retry backoff limit",
			"event", "worker_configuration_error",
			"retryBackoffLimit", w.retryBackoffLimit,
		)
		return
	}

	metrics.SetJobInterval(job.name, job.interval)
	var backoff time.Duration
	for {
		if contextErr := ctx.Err(); contextErr != nil {
			log.Info(
				"job stopped before run",
				"event", "worker_job_stopped",
				"error", contextErr,
			)
			return
		}
		started := time.Now()
		err := job.run(ctx)
		if ctx.Err() == nil {
			// A run that shutdown cut short says nothing about the job.
			metrics.ObserveJobRun(job.name, time.Since(started), err)
		}
		if err != nil {
			if contextErr := ctx.Err(); contextErr != nil {
				log.Info(
					"job stopped after cancellation",
					"event", "worker_job_stopped",
					"error", err,
					"contextError", contextErr,
				)
				return
			}
			log.Error("job failed", "event", "worker_job_error", "error", err)
			backoff = nextBackoff(backoff, w.retryBackoffLimit)
		} else {
			backoff = 0
		}

		delay := job.interval
		if backoff > 0 {
			delay = backoff
		}
		if !wait(ctx, delay) {
			log.Info(
				"job stopped while waiting",
				"event", "worker_job_stopped",
				"error", ctx.Err(),
			)
			return
		}
	}
}

func nextBackoff(current, limit time.Duration) time.Duration {
	if current == 0 {
		return min(time.Second, limit)
	}
	return min(2*current, limit)
}

func wait(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
