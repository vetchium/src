package agencycontacts

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/vetchium/src/typespec/orgs/marketplace/contacts"

	"backend/internal/db/sqlc"
)

// Why an agency may not create a Contact.
var (
	ErrNoSourcingListing = errors.New("agency has no listed sourcing Listing")
	ErrContactLimit      = errors.New("daily Contact limit reached")
)

// LockForNote locks the Contact that a note is written on, and creates it when
// the person has none (MKT-DAT-013). created says that this call created it.
//
// An existing Contact takes no Org lock. Only a missing one does, for the
// daily cap (MKT-CON-005). This transaction holds no Contact lock at that
// point, so it cannot deadlock with a request that holds the Org lock and
// waits for a Contact.
func LockForNote(
	ctx context.Context, q *sqlc.Queries, params sqlc.CreateOrgContactParams,
) (contact sqlc.LockOrgContactRow, created bool, err error) {
	person := sqlc.LockOrgContactParams{
		OrgDid: params.OrgDid, HubUserDid: params.HubUserDid,
	}
	contact, err = q.LockOrgContact(ctx, person)
	if !errors.Is(err, pgx.ErrNoRows) {
		return contact, false, err
	}
	if _, err := q.LockOrgForContacts(ctx, params.OrgDid); err != nil {
		return contact, false, fmt.Errorf("lock Org: %w", err)
	}
	// Another note may have created it while this one waited for the Org.
	contact, err = q.LockOrgContact(ctx, person)
	if !errors.Is(err, pgx.ErrNoRows) {
		return contact, false, err
	}
	listed, err := q.OrgHasListedSourcingListing(ctx, params.OrgDid)
	if err != nil {
		return contact, false, err
	}
	if !listed {
		return contact, false, ErrNoSourcingListing
	}
	count, err := q.CountOrgContactsCreatedOn(ctx, sqlc.CountOrgContactsCreatedOnParams{
		OrgDid: params.OrgDid, Day: params.Day,
	})
	if err != nil {
		return contact, false, err
	}
	if count >= contacts.MaxNewContactsPerDay {
		return contact, false, ErrContactLimit
	}
	created, err = CreateCounted(ctx, q, params)
	if err != nil {
		return contact, false, err
	}
	contact, err = q.LockOrgContact(ctx, person)
	if err != nil {
		return contact, false, fmt.Errorf("lock Contact: %w", err)
	}
	if created {
		if err := SyncPointer(ctx, q, params.OrgDid, params.HubUserDid, NoNotice); err != nil {
			return contact, false, err
		}
	}
	return contact, created, nil
}

// CreateCounted creates a Contact that counts toward the daily cap. The caller
// holds the Org lock, found no Contact, and checked the cap. created is false
// when a chat request from the Hub user created the Contact first; the caller
// then locks and uses that one.
func CreateCounted(
	ctx context.Context, q *sqlc.Queries, params sqlc.CreateOrgContactParams,
) (created bool, err error) {
	row, err := q.CreateOrgContact(ctx, params)
	if err != nil {
		return false, fmt.Errorf("create Contact: %w", err)
	}
	if row.CountedRows != row.CreatedRows || row.AuditRows != row.CreatedRows {
		return false, fmt.Errorf("incomplete Contact creation")
	}
	return row.CreatedRows == 1, nil
}
