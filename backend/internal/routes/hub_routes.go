package routes

import (
	"net/http"

	hubapplications "backend/handlers/hub/applications"
	hubarticles "backend/handlers/hub/articles"
	hubauth "backend/handlers/hub/auth"
	hubblocks "backend/handlers/hub/blocks"
	hubfollows "backend/handlers/hub/follows"
	hubmessages "backend/handlers/hub/messages"
	hubmoderation "backend/handlers/hub/moderation"
	hubopenings "backend/handlers/hub/openings"
	huboperations "backend/handlers/hub/operations"
	hubposts "backend/handlers/hub/posts"
	hubprofile "backend/handlers/hub/profile"
	hubsubscriptions "backend/handlers/hub/subscriptions"
	hubusers "backend/handlers/hub/users"
	"backend/handlers/portal"
	"backend/internal/apiserver"
	hubruntime "backend/internal/hub"
	"backend/internal/middleware"
	"backend/internal/openingtags"
)

func RegisterHubRoutes(mux *http.ServeMux, s *hubruntime.Server) {
	mux.HandleFunc("GET /healthz", apiserver.HealthCheck)
	mux.HandleFunc(
		"GET /api/hub/ping", portal.Ping(s.Runtime, s.Queries, "hub", s.TenantID),
	)

	hubAuth := middleware.HubAuth(s)
	recentAuth := middleware.RequireRecentHubAuthentication(
		s, middleware.RecentAuthenticationWindow,
	)
	mux.HandleFunc("POST /api/hub/request-signup", hubauth.RequestSignup(s))
	mux.HandleFunc(
		"POST /api/hub/get-signup-details", hubauth.GetSignupDetails(s),
	)
	mux.HandleFunc("POST /api/hub/complete-signup", hubauth.CompleteSignup(s))
	mux.HandleFunc(
		"POST /api/hub/find-hub-account", hubauth.FindHubAccount(s),
	)
	mux.HandleFunc("POST /api/hub/login", hubauth.Login(s))
	mux.HandleFunc("POST /api/hub/login/tfa", hubauth.VerifyTFA(s))
	mux.HandleFunc(
		"POST /api/hub/login/recovery-code", hubauth.VerifyRecoveryCode(s),
	)
	mux.HandleFunc("POST /api/hub/logout", hubauth.Logout(s))
	mux.Handle(
		"POST /api/hub/reauthenticate",
		hubAuth(hubauth.Reauthenticate(s)),
	)
	mux.HandleFunc(
		"POST /api/hub/request-password-reset",
		hubauth.RequestPasswordReset(s),
	)
	mux.HandleFunc(
		"POST /api/hub/complete-password-reset",
		hubauth.CompletePasswordReset(s),
	)
	mux.Handle(
		"POST /api/hub/change-password",
		hubAuth(recentAuth(hubauth.ChangePassword(s))),
	)
	mux.Handle(
		"POST /api/hub/request-email-change",
		hubAuth(recentAuth(hubauth.RequestEmailChange(s))),
	)
	mux.Handle(
		"POST /api/hub/confirm-email-change",
		hubAuth(hubauth.ConfirmEmailChange(s)),
	)
	mux.Handle(
		"POST /api/hub/start-totp-enrollment",
		hubAuth(recentAuth(hubauth.StartTOTPEnrollment(s))),
	)
	mux.Handle(
		"POST /api/hub/confirm-totp-enrollment",
		hubAuth(hubauth.ConfirmTOTPEnrollment(s)),
	)
	mux.Handle(
		"POST /api/hub/disable-totp",
		hubAuth(recentAuth(hubauth.DisableTOTP(s))),
	)
	mux.Handle(
		"POST /api/hub/regenerate-totp-recovery-codes",
		hubAuth(recentAuth(hubauth.RegenerateTOTPRecoveryCodes(s))),
	)
	for path, handler := range map[string]http.HandlerFunc{
		"POST /api/hub/blocks/block":              hubblocks.Block(s),
		"POST /api/hub/blocks/unblock":            hubblocks.Unblock(s),
		"POST /api/hub/blocks/list":               hubblocks.ListBlocks(s),
		"POST /api/hub/relationships/state":       hubblocks.State(s),
		"POST /api/hub/follows/follow":            hubfollows.Follow(s),
		"POST /api/hub/follows/unfollow":          hubfollows.Unfollow(s),
		"POST /api/hub/follows/list":              hubfollows.List(s),
		"POST /api/hub/users/search":              hubfollows.SearchUsers(s),
		"POST /api/hub/mutes/mute":                hubblocks.Mute(s),
		"POST /api/hub/mutes/unmute":              hubblocks.Unmute(s),
		"POST /api/hub/mutes/list":                hubblocks.ListMutes(s),
		"POST /api/hub/posts/create":              hubposts.Create(s),
		"POST /api/hub/posts/edit":                hubposts.Edit(s),
		"POST /api/hub/posts/remove":              hubposts.Remove(s),
		"POST /api/hub/posts/set-replies":         hubposts.SetReplies(s),
		"POST /api/hub/posts/list":                hubposts.List(s),
		"POST /api/hub/posts/get":                 hubposts.Get(s),
		"POST /api/hub/posts/reply":               hubposts.Reply(s),
		"POST /api/hub/posts/edit-reply":          hubposts.EditReply(s),
		"POST /api/hub/posts/remove-reply":        hubposts.RemoveReply(s),
		"POST /api/hub/posts/hide-reply":          hubposts.HideReply(s),
		"POST /api/hub/posts/unhide-reply":        hubposts.UnhideReply(s),
		"POST /api/hub/posts/list-replies":        hubposts.ListReplies(s),
		"POST /api/hub/posts/locate-reply":        hubposts.LocateReply(s),
		"POST /api/hub/posts/list-author-replies": hubposts.ListAuthorReplies(s),
		"POST /api/hub/posts/create-quote":        hubposts.CreateQuote(s),
		"POST /api/hub/posts/list-quotes":         hubposts.ListQuotes(s),
		"POST /api/hub/posts/repeat":              hubposts.Repeat(s),
		"POST /api/hub/posts/undo-repeat":         hubposts.UndoRepeat(s),
		"POST /api/hub/timeline/list":             hubposts.ListTimeline(s),
		"POST /api/hub/profile/read-cards":        hubprofile.ReadCards(s),
		"POST /api/hub/moderation/report":         hubmoderation.Report(s),
	} {
		mux.Handle(path, hubAuth(handler))
	}
	mux.Handle("GET /api/hub/my-info", hubAuth(hubusers.MyInfo(s)))
	mux.Handle("POST /api/hub/set-preferred-job-countries", hubAuth(hubusers.SetPreferredJobCountries(s)))
	mux.Handle(
		"POST /api/hub/set-preferred-language",
		hubAuth(hubusers.SetPreferredLanguage(s)),
	)
	mux.Handle(
		"POST /api/hub/set-resident-country",
		hubAuth(hubusers.SetResidentCountry(s)),
	)
	mux.Handle(
		"POST /api/hub/set-agencies-may-message",
		hubAuth(hubusers.SetAgenciesMayMessage(s)),
	)
	mux.Handle("POST /api/hub/set-ideal-job", hubAuth(hubusers.SetIdealJob(s)))
	mux.Handle(
		"POST /api/hub/set-looking-for-job",
		hubAuth(hubusers.SetLookingForJob(s)),
	)
	mux.Handle(
		"POST /api/hub/dismiss-job-search-prompt",
		hubAuth(hubusers.DismissJobSearchPrompt(s)),
	)
	mux.Handle(
		"GET /api/hub/my-subscription",
		hubAuth(hubsubscriptions.MySubscription(s)),
	)
	mux.Handle(
		"POST /api/hub/set-subscription-plan",
		hubAuth(hubsubscriptions.SetSubscriptionPlan(s)),
	)
	mux.Handle(
		"POST /api/hub/profile/set-public-fields",
		hubAuth(hubprofile.SetPublicFields(s)),
	)
	mux.Handle("POST /api/hub/profile/save-certification",
		hubAuth(hubprofile.SaveCertification(s)))
	mux.Handle("POST /api/hub/profile/delete-certification",
		hubAuth(hubprofile.DeleteCertification(s)))
	mux.Handle("POST /api/hub/profile/save-website",
		hubAuth(hubprofile.SaveWebsite(s)))
	mux.Handle("POST /api/hub/profile/delete-website",
		hubAuth(hubprofile.DeleteWebsite(s)))
	mux.Handle("POST /api/hub/profile/add-language",
		hubAuth(hubprofile.AddLanguageAbility(s)))
	mux.Handle("POST /api/hub/profile/delete-language",
		hubAuth(hubprofile.DeleteLanguageAbility(s)))
	mux.Handle("POST /api/hub/profile/save-work-experience",
		hubAuth(hubprofile.SaveWorkExperience(s)))
	mux.Handle("POST /api/hub/profile/delete-work-experience",
		hubAuth(hubprofile.DeleteWorkExperience(s)))
	mux.Handle("POST /api/hub/profile/save-education",
		hubAuth(hubprofile.SaveEducation(s)))
	mux.Handle("POST /api/hub/profile/delete-education",
		hubAuth(hubprofile.DeleteEducation(s)))
	mux.Handle("POST /api/hub/profile/read",
		hubAuth(hubprofile.Read(s)))
	mux.Handle("POST /api/hub/list-org-openings",
		hubAuth(hubopenings.List(s)))
	mux.Handle("POST /api/hub/get-org-opening",
		hubAuth(hubopenings.Get(s)))
	mux.Handle("POST /api/hub/search-openings",
		hubAuth(hubopenings.Search(s)))
	mux.Handle("POST /api/hub/suggest-opening-orgs",
		hubAuth(hubopenings.SuggestOrgs(s)))
	mux.Handle("POST /api/hub/list-opening-tags",
		hubAuth(openingtags.Handler(s, s.Queries)))
	mux.Handle("POST /api/hub/profile/professional-email/list",
		hubAuth(hubprofile.ListProfessionalEmails(s)))
	mux.Handle("POST /api/hub/profile/professional-email/add",
		hubAuth(hubprofile.AddProfessionalEmail(s)))
	mux.Handle("POST /api/hub/profile/professional-email/delete",
		hubAuth(hubprofile.DeleteProfessionalEmail(s)))
	mux.Handle("POST /api/hub/profile/professional-email/request-code",
		hubAuth(hubprofile.RequestProfessionalEmailCode(s)))
	mux.Handle("POST /api/hub/profile/professional-email/verify",
		hubAuth(hubprofile.VerifyProfessionalEmailCode(s)))
	mux.Handle("POST /api/hub/profile/picture/remove",
		hubAuth(hubprofile.RemovePicture(s)))
	mux.Handle("POST /api/hub/profile/picture/upload",
		hubAuth(hubprofile.UploadPicture(s)))
	for path, handler := range map[string]http.Handler{
		"POST /api/hub/articles/create":        hubarticles.Create(s),
		"POST /api/hub/articles/autosave":      hubarticles.Autosave(s),
		"POST /api/hub/articles/save-version":  hubarticles.SaveVersion(s),
		"POST /api/hub/articles/set-slug":      hubarticles.SetSlug(s),
		"POST /api/hub/articles/publish":       hubarticles.Publish(s),
		"POST /api/hub/articles/unpublish":     hubarticles.Unpublish(s),
		"POST /api/hub/articles/delete":        hubarticles.Delete(s),
		"POST /api/hub/articles/list-mine":     hubarticles.ListMine(s),
		"POST /api/hub/articles/count-mine":    hubarticles.CountMine(s),
		"POST /api/hub/articles/get-mine":      hubarticles.GetMine(s),
		"POST /api/hub/articles/list-versions": hubarticles.ListVersions(s),
		"POST /api/hub/articles/get-version":   hubarticles.GetVersion(s),
		"POST /api/hub/articles/upload-image":  hubarticles.UploadImage(s),
		"POST /api/hub/articles/get":           hubarticles.Get(s),
	} {
		mux.Handle(path, hubAuth(handler))
	}
	mux.Handle("GET /api/hub/profile/alias/state",
		hubAuth(hubprofile.AliasState(s)))
	mux.Handle("POST /api/hub/profile/alias/set",
		hubAuth(hubprofile.SetAlias(s)))
	mux.Handle("POST /api/hub/apply-to-opening",
		hubAuth(hubapplications.Apply(s)))
	mux.Handle("POST /api/hub/withdraw-application",
		hubAuth(hubapplications.Withdraw(s)))
	mux.Handle("POST /api/hub/accept-application-offer",
		hubAuth(hubapplications.AcceptOffer(s)))
	mux.Handle("POST /api/hub/decline-application-offer",
		hubAuth(hubapplications.DeclineOffer(s)))
	mux.Handle("POST /api/hub/accept-application-interview",
		hubAuth(hubapplications.AcceptInterview(s)))
	mux.Handle("POST /api/hub/request-application-interview-reschedule",
		hubAuth(hubapplications.RequestInterviewReschedule(s)))
	mux.Handle("POST /api/hub/give-application-background-check-consent",
		hubAuth(hubapplications.GiveBackgroundCheckConsent(s)))
	mux.Handle("POST /api/hub/decline-application-background-check-consent",
		hubAuth(hubapplications.DeclineBackgroundCheckConsent(s)))
	mux.Handle("POST /api/hub/list-my-applications",
		hubAuth(hubapplications.List(s)))
	mux.Handle("GET /api/hub/my-application-counts",
		hubAuth(hubapplications.Counts(s)))
	mux.Handle("POST /api/hub/find-my-opening-application",
		hubAuth(hubapplications.FindForOpening(s)))
	mux.Handle("POST /api/hub/get-my-application",
		hubAuth(hubapplications.Get(s)))
	mux.Handle("POST /api/hub/list-conversations",
		hubAuth(hubmessages.ListConversations(s)))
	mux.Handle("POST /api/hub/get-conversation",
		hubAuth(hubmessages.GetConversation(s)))
	mux.Handle("POST /api/hub/reply-to-conversation",
		hubAuth(hubmessages.ReplyToConversation(s)))
	mux.Handle("POST /api/hub/delete-message",
		hubAuth(hubmessages.DeleteMessage(s)))
	mux.Handle("GET /api/hub/count-awaiting-conversations",
		hubAuth(hubmessages.CountAwaitingConversations(s)))
	mux.Handle("POST /api/hub/mark-conversation-read",
		hubAuth(hubmessages.MarkConversationRead(s)))
	mux.Handle("POST /api/hub/list-chat-requests",
		hubAuth(hubmessages.ListChatRequests(s)))
	mux.Handle("POST /api/hub/accept-chat-request",
		hubAuth(hubmessages.AcceptChatRequest(s)))
	mux.Handle("POST /api/hub/decline-chat-request",
		hubAuth(hubmessages.DeclineChatRequest(s)))
	mux.Handle("POST /api/hub/send-chat-request",
		hubAuth(hubmessages.SendChatRequest(s)))
	mux.Handle("POST /api/hub/list-opening-agencies",
		hubAuth(hubmessages.ListOpeningAgencies(s)))
	mux.Handle("POST /api/hub/operations/status",
		hubAuth(huboperations.Status(s)))
}
