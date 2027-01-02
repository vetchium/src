package appconfig

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestTenantObjectStorageTopology(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	for _, file := range []string{"docker-compose.json", "docker-compose-ci.json"} {
		t.Run(file, func(t *testing.T) {
			var topology struct {
				Services map[string]json.RawMessage `json:"services"`
				Volumes  map[string]json.RawMessage `json:"volumes"`
			}
			readStorageTopology(t, filepath.Join(root, file), &topology)
			for _, tenant := range []string{"sgp", "usa1", "deu", "ind1"} {
				name := "seaweedfs-" + tenant
				var service struct {
					Image    string                     `json:"image"`
					Command  []string                   `json:"command"`
					Networks map[string]json.RawMessage `json:"networks"`
					Ports    json.RawMessage            `json:"ports"`
					Volumes  []struct {
						Source string `json:"source"`
						Target string `json:"target"`
					} `json:"volumes"`
					Secrets []struct {
						Source string `json:"source"`
					} `json:"secrets"`
				}
				if data, ok := topology.Services[name]; !ok {
					t.Errorf("missing %s", name)
				} else if err := json.Unmarshal(data, &service); err != nil {
					t.Fatal(err)
				}
				checkSeaweedFSService(t, name, service.Image, service.Command, len(service.Ports))
				_, backend := service.Networks[tenant+"_backend"]
				_, media := service.Networks[tenant+"_media_access"]
				if !backend || !media || len(service.Networks) != 2 {
					t.Errorf("%s networks = %v", name, service.Networks)
				}
				volume := "seaweed-data-" + tenant
				dataVolumes := 0
				for _, mount := range service.Volumes {
					if mount.Target == "/data" {
						dataVolumes++
						if mount.Source != volume {
							t.Errorf("%s mounts %s at /data", name, mount.Source)
						}
					}
				}
				if _, ok := topology.Volumes[volume]; !ok || dataVolumes != 1 {
					t.Errorf("%s lacks isolated persistent volume %s", name, volume)
				}
				if len(service.Secrets) != 1 || service.Secrets[0].Source != "seaweed_s3_"+tenant+"_config" {
					t.Errorf("%s lacks tenant S3 identity secret", name)
				}
				for _, role := range []string{"admin-api", "hub-api", "mesh-api", "orgs-api", "workers"} {
					name := role + "-" + tenant
					var service struct {
						Secrets []struct {
							Source string `json:"source"`
							Target string `json:"target"`
						} `json:"secrets"`
					}
					if err := json.Unmarshal(topology.Services[name], &service); err != nil {
						t.Fatal(err)
					}
					for _, key := range []string{"access_key", "secret_key"} {
						found := false
						for _, secret := range service.Secrets {
							if secret.Source == "seaweed_s3_"+tenant+"_"+key && secret.Target == "/run/secrets/seaweed_s3_"+key {
								found = true
							}
						}
						if !found {
							t.Errorf("%s lacks tenant %s", name, key)
						}
					}
				}
			}
		})
	}

	for _, tenant := range []string{"sgp", "usa1", "deu", "ind1"} {
		t.Run("production/"+tenant, func(t *testing.T) {
			var topology struct {
				Services map[string]json.RawMessage `json:"services"`
				Volumes  map[string]json.RawMessage `json:"volumes"`
			}
			readStorageTopology(t, filepath.Join(root, "deploy", "production", tenant, "stack.json"), &topology)
			var service struct {
				Image    string          `json:"image"`
				Command  []string        `json:"command"`
				Networks []string        `json:"networks"`
				Ports    json.RawMessage `json:"ports"`
				Volumes  []string        `json:"volumes"`
				Secrets  []string        `json:"secrets"`
			}
			if data, ok := topology.Services["seaweedfs"]; !ok {
				t.Error("missing seaweedfs")
			} else if err := json.Unmarshal(data, &service); err != nil {
				t.Fatal(err)
			}
			checkSeaweedFSService(t, "seaweedfs", service.Image, service.Command, len(service.Ports))
			if !slices.Equal(service.Networks, []string{"backend", "media_access"}) {
				t.Errorf("seaweedfs networks = %v", service.Networks)
			}
			if _, ok := topology.Volumes["seaweed-data"]; !ok || !slices.Equal(service.Volumes, []string{"seaweed-data:/data"}) {
				t.Errorf("seaweedfs lacks persistent volume seaweed-data")
			}
			if !slices.Equal(service.Secrets, []string{"seaweed_s3_config"}) {
				t.Errorf("seaweedfs lacks S3 identity secret")
			}
			for _, role := range []string{"hub-api", "mesh-api", "workers"} {
				var service struct {
					Secrets []string `json:"secrets"`
				}
				if err := json.Unmarshal(topology.Services[role], &service); err != nil {
					t.Fatal(err)
				}
				for _, key := range []string{"access_key", "secret_key"} {
					found := false
					for _, secret := range service.Secrets {
						if secret == "seaweed_s3_"+key {
							found = true
						}
					}
					if !found {
						t.Errorf("%s lacks %s", role, key)
					}
				}
			}
		})
	}
}

// The tenant's Traefik is the media origin: it alone shares media_access with
// SeaweedFS, and its media router admits only signed reads of one object.
func TestTenantMediaOrigin(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	for _, file := range []string{"docker-compose.json", "docker-compose-ci.json"} {
		var topology struct {
			Services map[string]struct {
				Networks map[string]json.RawMessage `json:"networks"`
			} `json:"services"`
			Networks map[string]json.RawMessage `json:"networks"`
		}
		readStorageTopology(t, filepath.Join(root, file), &topology)
		for _, tenant := range []string{"sgp", "usa1", "deu", "ind1"} {
			network := tenant + "_media_access"
			if _, ok := topology.Networks[network]; !ok {
				t.Errorf("%s lacks %s", file, network)
			}
			var members []string
			for name, service := range topology.Services {
				if _, ok := service.Networks[network]; ok {
					members = append(members, name)
				}
			}
			slices.Sort(members)
			if want := []string{"seaweedfs-" + tenant, "traefik-" + tenant}; !slices.Equal(members, want) {
				t.Errorf("%s %s members = %v, want %v", file, network, members, want)
			}
			checkMediaRoute(t, filepath.Join(root, "traefik", tenant+".json"),
				"media."+tenant+".localhost", "http://seaweedfs-"+tenant+":8333")
		}
	}
	for _, tenant := range []string{"sgp", "usa1", "deu", "ind1"} {
		var stack struct {
			Services map[string]struct {
				Networks []string `json:"networks"`
			} `json:"services"`
			Networks map[string]json.RawMessage `json:"networks"`
		}
		readStorageTopology(t, filepath.Join(root, "deploy", "production", tenant, "stack.json"), &stack)
		var members []string
		for name, service := range stack.Services {
			if slices.Contains(service.Networks, "media_access") {
				members = append(members, name)
			}
		}
		slices.Sort(members)
		if len(stack.Networks["media_access"]) == 0 || !slices.Equal(members, []string{"seaweedfs", "traefik"}) {
			t.Errorf("%s production media_access members = %v", tenant, members)
		}
		if slices.Contains(stack.Services["traefik"].Networks, "backend") {
			t.Errorf("%s production Traefik joins the backend network", tenant)
		}
		checkMediaRoute(t, filepath.Join(root, "deploy", "production", tenant, "traefik.json"),
			"media."+tenant+".vetchium.com", "http://seaweedfs:8333")
		checkMediaRoute(t, filepath.Join(root, "deploy", "staging", tenant, "traefik.json"),
			tenant+"-media.vetchium.com", "http://seaweedfs:8333")
	}
}

// The Admin portal's CSP admits only the media origin that its container
// names, which must be the one admin-api signs for (MOD-CAS-007).
func TestAdminPortalNamesItsMediaOrigin(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	check := func(topology, service, config string) {
		var stack struct {
			Services map[string]json.RawMessage `json:"services"`
		}
		readStorageTopology(t, filepath.Join(root, topology), &stack)
		var portal struct {
			Environment map[string]string `json:"environment"`
		}
		if err := json.Unmarshal(stack.Services[service], &portal); err != nil {
			t.Fatalf("%s %s: %v", topology, service, err)
		}
		var tenant struct {
			ObjectStorage struct {
				MediaBaseURL string `json:"mediaBaseURL"`
			} `json:"objectStorage"`
		}
		readStorageTopology(t, filepath.Join(root, config), &tenant)
		if got, want := portal.Environment["VETCHIUM_MEDIA_ORIGIN"],
			tenant.ObjectStorage.MediaBaseURL; got != want {
			t.Errorf("%s %s media origin = %q, want %q", topology, service, got, want)
		}
	}
	for _, tenant := range []string{"sgp", "usa1", "deu", "ind1"} {
		check("docker-compose.json", "admin-ui-"+tenant,
			filepath.Join("config", tenant+".json"))
		check("docker-compose-ci.json", "admin-ui-"+tenant,
			filepath.Join("config", "ci", tenant+".json"))
		check(filepath.Join("deploy", "production", tenant, "stack.json"), "admin-ui",
			filepath.Join("deploy", "production", tenant, "config.json"))
	}
}

func checkMediaRoute(t *testing.T, path, host, upstream string) {
	t.Helper()
	var dynamic struct {
		HTTP struct {
			Routers map[string]struct {
				Rule          string   `json:"rule"`
				Service       string   `json:"service"`
				Middlewares   []string `json:"middlewares"`
				Observability struct {
					AccessLogs *bool `json:"accessLogs"`
				} `json:"observability"`
			} `json:"routers"`
			Middlewares map[string]struct {
				Headers struct {
					CustomRequestHeaders  map[string]string `json:"customRequestHeaders"`
					CustomResponseHeaders map[string]string `json:"customResponseHeaders"`
				} `json:"headers"`
			} `json:"middlewares"`
			Services map[string]struct {
				LoadBalancer struct {
					Servers []struct {
						URL string `json:"url"`
					} `json:"servers"`
					PassHostHeader bool `json:"passHostHeader"`
				} `json:"loadBalancer"`
			} `json:"services"`
		} `json:"http"`
	}
	readStorageTopology(t, path, &dynamic)
	router := dynamic.HTTP.Routers["media"]
	for _, required := range []string{
		"Host(`" + host + "`)", "(Method(`GET`) || Method(`HEAD`))",
		"PathRegexp(`^/(hub-profile-pictures|org-logos|org-offer-letters|hub-article-images)/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)",
	} {
		if !strings.Contains(router.Rule, required) {
			t.Errorf("%s media rule lacks %s", path, required)
		}
	}
	if router.Observability.AccessLogs == nil || *router.Observability.AccessLogs {
		t.Errorf("%s media router writes access logs of signed URLs", path)
	}
	if !slices.Contains(router.Middlewares, "media-headers") {
		t.Errorf("%s media router lacks media-headers", path)
	}
	headers := dynamic.HTTP.Middlewares["media-headers"].Headers
	if value, ok := headers.CustomRequestHeaders["Authorization"]; !ok || value != "" {
		t.Errorf("%s media-headers keeps the request Authorization header", path)
	}
	for name, want := range map[string]string{
		"X-Content-Type-Options": "nosniff",
		"Referrer-Policy":        "no-referrer",
		"Cache-Control":          "private, no-store",
		"Server":                 "",
	} {
		if value, ok := headers.CustomResponseHeaders[name]; !ok || value != want {
			t.Errorf("%s media-headers %s = %q, want %q", path, name, value, want)
		}
	}
	service := dynamic.HTTP.Services[router.Service].LoadBalancer
	if len(service.Servers) != 1 || service.Servers[0].URL != upstream || !service.PassHostHeader {
		t.Errorf("%s media service = %+v, want %s with the browser Host", path, service, upstream)
	}
}

// checkSeaweedFSService requires the pinned image, no published port, and a
// command line that keeps the master, volume server, and filer on loopback so
// only the authenticated S3 gateway is reachable from the backend network,
// and lets every bucket grow volumes.
func checkSeaweedFSService(t *testing.T, name, image string, command []string, ports int) {
	t.Helper()
	if !strings.Contains(image, "seaweedfs:4.47@sha256:") {
		t.Errorf("%s image is not pinned: %q", name, image)
	}
	if ports != 0 {
		t.Errorf("%s publishes ports", name)
	}
	for _, flag := range []string{"-ip=127.0.0.1", "-ip.bind=127.0.0.1", "-s3.ip.bind=0.0.0.0", "-filer", "-s3.iam=false", "-volume.max=0"} {
		if !slices.Contains(command, flag) {
			t.Errorf("%s command lacks %s", name, flag)
		}
	}
}

func readStorageTopology(t *testing.T, path string, dst any) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, dst); err != nil {
		t.Fatal(err)
	}
}
