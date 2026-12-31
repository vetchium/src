package handlerauth

import (
	"net/url"

	"github.com/vetchium/src/typespec/common"
)

// EmailLink builds an emailed link to a page of the global portal at
// baseURL. The portal is shared by every tenant, so the link names the data
// country of the account and the location of its tenant (CS-SGN-004); token is
// omitted when empty.
func EmailLink(
	baseURL, path string, country common.CountryCode, location, token string,
) string {
	query := url.Values{
		"country":  {string(country)},
		"location": {location},
	}
	if token != "" {
		query.Set("token", token)
	}
	return baseURL + path + "?" + query.Encode()
}
