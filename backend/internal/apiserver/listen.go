package apiserver

import (
	"fmt"
	"net"
	"os"
)

// ListenAddressEnv names the per-process override for the HTTP listen address.
const ListenAddressEnv = "LISTEN_ADDRESS"

// DefaultListenAddress is the port every container image, Compose service, and
// deployment manifest expects. Changing it breaks the healthchecks and Traefik
// routing that address services by name on this port.
const DefaultListenAddress = ":8080"

// MetricsListenAddressEnv names the address a process serves its metrics on.
// Unset means no metrics listener: only the stacks that run a scraper set it.
const MetricsListenAddressEnv = "METRICS_LISTEN_ADDRESS"

// ListenAddress reports the address this process binds its HTTP server to.
//
// Each tenant service listens on the same port inside its own container, so the
// default is what production uses. The override exists for development, where
// several APIs run as ordinary processes on one host and cannot all take 8080.
func ListenAddress() (string, error) {
	return listenAddress(ListenAddressEnv, DefaultListenAddress)
}

// MetricsListenAddress reports the address this process serves its metrics
// on, or "" when it serves none.
func MetricsListenAddress() (string, error) {
	return listenAddress(MetricsListenAddressEnv, "")
}

func listenAddress(env, fallback string) (string, error) {
	address := os.Getenv(env)
	if address == "" {
		return fallback, nil
	}
	port, err := listenPort(env, address)
	if err != nil {
		return "", err
	}
	if _, err := net.LookupPort("tcp", port); err != nil {
		return "", fmt.Errorf("%s must name a TCP port, got %q", env, address)
	}
	return address, nil
}

// listenPort extracts the port from a Go listen address, which may omit the
// host entirely as ":8080" does.
func listenPort(env, address string) (string, error) {
	_, port, err := net.SplitHostPort(address)
	if err != nil || port == "" {
		return "", fmt.Errorf(
			"%s must be a host:port listen address, got %q", env, address,
		)
	}
	return port, nil
}
