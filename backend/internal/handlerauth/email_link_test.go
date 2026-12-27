package handlerauth

import (
	"testing"

	"github.com/vetchium/src/typespec/common"
)

func TestEmailLinkNamesTheCountryAndLocation(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		path, location, token, want string
		country                     common.CountryCode
	}{
		{
			path: "/reset-password", country: "DE", location: "germany",
			token: "a+b/c",
			want: "https://vetchium.com/reset-password" +
				"?country=DE&location=germany&token=a%2Bb%2Fc",
		},
		{
			path: "/login", country: "MX", location: "us-east",
			want: "https://vetchium.com/login?country=MX&location=us-east",
		},
	} {
		got := EmailLink(
			"https://vetchium.com", tt.path, tt.country, tt.location, tt.token,
		)
		if got != tt.want {
			t.Errorf("EmailLink(%q) = %q, want %q", tt.path, got, tt.want)
		}
	}
}
