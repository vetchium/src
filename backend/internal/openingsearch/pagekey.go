package openingsearch

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"slices"

	"github.com/vetchium/src/typespec/common"
	"github.com/vetchium/src/typespec/directory"
	openingsspec "github.com/vetchium/src/typespec/hub/openings"
)

var ErrInvalidPaginationKey = errors.New("invalid Opening search pagination key")

// place is where one tenant's part of a search continues: at its first result
// (the zero value), after a result, or nowhere.
type place struct {
	End   bool                                `json:"end,omitempty"`
	After *openingsspec.OpeningSearchPosition `json:"after,omitempty"`
}

// pageKey is what a pagination key holds. It is not authenticated: everything
// in it is checked when it comes back, and a tenant that it names must be one
// that the search asks.
type pageKey struct {
	// Binding is a digest of the filters, the sort, any ideal-job text, and
	// the scope, so the key holds none of them and the text never.
	Binding string                       `json:"binding"`
	Tenants map[directory.TenantID]place `json:"tenants"`
}

func bindingOf(
	query openingsspec.OpeningSearchQuery, scope openingsspec.OpeningSearchScope,
) (string, error) {
	if scope == "" {
		scope = openingsspec.ScopeAll
	}
	data, err := json.Marshal(struct {
		Filters  filters
		Sort     openingsspec.OpeningSearchSort
		IdealJob *string
		Scope    openingsspec.OpeningSearchScope
	}{filtersFor(query), query.EffectiveSort(), idealJobText(query), scope})
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:]), nil
}

func decodePlaces(
	key *common.PaginationKey, binding string, scope []directory.TenantID,
) (map[directory.TenantID]place, error) {
	if key == nil {
		return map[directory.TenantID]place{}, nil
	}
	if !openingsspec.IsOpeningSearchPaginationKey(*key) {
		return nil, ErrInvalidPaginationKey
	}
	data, err := base64.RawURLEncoding.DecodeString(string(*key))
	if err != nil {
		return nil, ErrInvalidPaginationKey
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var actual pageKey
	if err := decoder.Decode(&actual); err != nil || decoder.Decode(&struct{}{}) != io.EOF ||
		actual.Binding != binding || actual.Tenants == nil {
		return nil, ErrInvalidPaginationKey
	}
	for tenant, at := range actual.Tenants {
		// Exactly one of the end mark and a position.
		if !slices.Contains(scope, tenant) || at.End == (at.After != nil) ||
			(at.After != nil && !at.After.Valid()) {
			return nil, ErrInvalidPaginationKey
		}
	}
	return actual.Tenants, nil
}

func encodePlaces(
	binding string, places map[directory.TenantID]place,
) (common.PaginationKey, error) {
	data, err := json.Marshal(pageKey{Binding: binding, Tenants: places})
	if err != nil {
		return "", err
	}
	key := common.PaginationKey(base64.RawURLEncoding.EncodeToString(data))
	if !openingsspec.IsOpeningSearchPaginationKey(key) {
		return "", errors.New("opening search pagination key is too long")
	}
	return key, nil
}
