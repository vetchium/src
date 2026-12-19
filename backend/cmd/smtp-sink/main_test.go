package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/smtp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
)

func startSink(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serve(ctx, slog.New(slog.DiscardHandler), listener) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	return listener.Addr().String()
}

func TestCountsDeliveredMessages(t *testing.T) {
	address := startSink(t)
	before := testutil.ToFloat64(messages)
	for i := range 2 {
		body := fmt.Sprintf("Subject: test %d\r\n\r\nhello\r\n", i)
		err := smtp.SendMail(
			address, nil, "from@example.test",
			[]string{"to@example.test"}, []byte(body),
		)
		if err != nil {
			t.Fatalf("SendMail %d: %v", i, err)
		}
	}
	if got := testutil.ToFloat64(messages) - before; got != 2 {
		t.Fatalf("messages counted = %v, want 2", got)
	}
}

func TestRejectsUnknownCommand(t *testing.T) {
	connection, err := net.Dial("tcp", startSink(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = connection.Close() }()
	reader := bufio.NewReader(connection)
	if _, err := reader.ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(connection, "STARTTLS\r\n"); err != nil {
		t.Fatal(err)
	}
	line, err := reader.ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "502") {
		t.Fatalf("reply = %q, %v, want 502", line, err)
	}
}

func TestOverlongLineClosesConnection(t *testing.T) {
	connection, err := net.Dial("tcp", startSink(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = connection.Close() }()
	if err := connection.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(connection)
	if _, err := reader.ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(connection, strings.Repeat("A", maxLineBytes+10)+"\r\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := reader.ReadString('\n'); err == nil {
		t.Fatal("connection stayed open after an over-long line")
	}
}

// Each connection must release its goroutine once the message is delivered,
// not hold it until shutdown.
func TestConnectionsDoNotLeakGoroutines(t *testing.T) {
	address := startSink(t)
	send := func() {
		err := smtp.SendMail(
			address, nil, "from@example.test",
			[]string{"to@example.test"}, []byte("Subject: leak\r\n\r\nhello\r\n"),
		)
		if err != nil {
			t.Fatal(err)
		}
	}
	send()
	baseline := runtime.NumGoroutine()
	for range 50 {
		send()
	}
	deadline := time.Now().Add(5 * time.Second)
	for runtime.NumGoroutine() > baseline+5 {
		if time.Now().After(deadline) {
			t.Fatalf("goroutines = %d after 50 messages, baseline %d",
				runtime.NumGoroutine(), baseline)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
