package mesh

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	directoryspec "github.com/vetchium/src/typespec/directory"

	"backend/internal/apiserver"
	"backend/internal/directoryclient"
	"backend/internal/meshapi"
	"backend/internal/meshidentity"
	"backend/internal/shardtest"
)

// The caller must hold the viewer's number; the handle is not asked about.
func TestPeerViewerChecksTheViewersNumber(t *testing.T) {
	const did = "018f7e32-7b5a-7d31-8fd0-000000000001"
	directory := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch {
			case strings.HasSuffix(r.URL.Path, "/list-country-shards"):
				_, _ = io.WriteString(w, `{"country_shards":[{"country_shard_id":101,`+
					`"data_country":"IN","tenant_id":"sgp","version":1}]}`)
			case strings.HasSuffix(r.URL.Path, "/resolve-principal"):
				_, _ = io.WriteString(w, `{"principal_type":"hub_user",`+
					`"principal_did":"`+did+`","country_shard_id":101,`+
					`"country_shard_version":1}`)
			default:
				t.Errorf("unexpected directory call %s", r.URL.Path)
			}
		}))
	defer directory.Close()
	s := &meshapi.Server{
		Runtime: apiserver.New(nil, slog.New(slog.DiscardHandler)),
		Directory: directoryclient.New(
			directory.URL, "", "credential", time.Second),
		Shards: shardtest.Holders{101: "sgp"},
	}
	for caller, want := range map[directoryspec.TenantID]int{
		"sgp": http.StatusOK, "deu": http.StatusNotFound,
	} {
		request := httptest.NewRequestWithContext(
			meshidentity.WithTenant(context.Background(), caller),
			http.MethodPost, "/", nil)
		response := httptest.NewRecorder()
		if admitted := peerViewer(s, response, request, did); admitted !=
			(want == http.StatusOK) || response.Code != want {
			t.Errorf("%s: admitted = %t, status %d", caller, admitted, response.Code)
		}
	}
}
