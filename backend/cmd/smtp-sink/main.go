// Command smtp-sink accepts every SMTP message, drops it, and counts it. The
// profiling environment points the workers at it so outbound mail costs
// nothing and measures nothing but the senders. It is not a mail server: it
// has no TLS and never authenticates, which matches the profiling `smtp`
// configuration (`startTLS: disabled`, no credentials).
package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"backend/internal/metrics"
	"backend/internal/service"
)

const (
	listenAddressEnv   = "SMTP_SINK_LISTEN_ADDRESS"
	defaultListen      = ":2525"
	maxLineBytes       = 4096
	maxMessageBytes    = 50 << 20
	connectionDeadline = 5 * time.Minute
)

var messages = prometheus.NewCounter(prometheus.CounterOpts{
	Name: "smtp_sink_messages_total",
	Help: "Messages accepted and dropped by the SMTP sink.",
})

func main() {
	service.MainWithoutServer("smtp-sink", run)
}

func run(log *slog.Logger) error {
	metrics.Register(messages)
	address := os.Getenv(listenAddressEnv)
	if address == "" {
		address = defaultListen
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", address, err)
	}
	ctx, stop := service.SignalContext()
	defer stop()

	errs := make(chan error, 1)
	go func() { errs <- serve(ctx, log, listener) }()
	metricsErr := service.ServeMetrics(ctx, log)
	stop()
	return errors.Join(metricsErr, <-errs)
}

// serve accepts connections until ctx is cancelled, then waits for the open
// sessions to finish.
func serve(ctx context.Context, log *slog.Logger, listener net.Listener) error {
	go func() {
		<-ctx.Done()
		_ = listener.Close()
	}()
	var sessions sync.WaitGroup
	defer sessions.Wait()
	for {
		connection, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("accept SMTP connection: %w", err)
		}
		sessions.Add(1)
		go func() {
			defer sessions.Done()
			defer func() { _ = connection.Close() }()
			go func() {
				<-ctx.Done()
				_ = connection.Close()
			}()
			if err := session(connection); err != nil && ctx.Err() == nil {
				log.Debug("SMTP session ended", "error", err)
			}
		}()
	}
}

var errLineTooLong = errors.New("line exceeds 4096 bytes")
var errMessageTooLarge = errors.New("message exceeds 50 MiB")

// session speaks the minimum SMTP the workers' sender needs. A protocol
// violation or an oversize line or message closes the connection.
func session(connection net.Conn) error {
	if err := connection.SetDeadline(time.Now().Add(connectionDeadline)); err != nil {
		return err
	}
	reader := bufio.NewReaderSize(connection, maxLineBytes)
	reply := func(line string) error {
		_, err := io.WriteString(connection, line+"\r\n")
		return err
	}
	if err := reply("220 smtp-sink ready"); err != nil {
		return err
	}
	for {
		line, err := readLine(reader)
		if err != nil {
			return err
		}
		verb, _, _ := strings.Cut(strings.TrimSpace(line), " ")
		switch strings.ToUpper(verb) {
		case "EHLO", "HELO":
			err = reply("250 smtp-sink")
		case "MAIL", "RCPT":
			err = reply("250 OK")
		case "RSET", "NOOP":
			err = reply("250 OK")
		case "DATA":
			if err = reply("354 End data with <CR><LF>.<CR><LF>"); err != nil {
				return err
			}
			if err = discardData(reader); err != nil {
				return err
			}
			messages.Inc()
			err = reply("250 OK queued")
		case "QUIT":
			_ = reply("221 Bye")
			return nil
		default:
			err = reply("502 Command not implemented")
		}
		if err != nil {
			return err
		}
	}
}

// readLine returns one CRLF-terminated line, failing when it is longer than
// maxLineBytes.
func readLine(reader *bufio.Reader) (string, error) {
	line, err := reader.ReadSlice('\n')
	if errors.Is(err, bufio.ErrBufferFull) {
		return "", errLineTooLong
	}
	if err != nil {
		return "", err
	}
	return string(bytes.TrimRight(line, "\r\n")), nil
}

// discardData reads until the lone "." line, counting bytes only to bound the
// message.
func discardData(reader *bufio.Reader) error {
	total := 0
	for {
		line, err := readLine(reader)
		if err != nil {
			return err
		}
		if line == "." {
			return nil
		}
		total += len(line) + 2
		if total > maxMessageBytes {
			return errMessageTooLarge
		}
	}
}
