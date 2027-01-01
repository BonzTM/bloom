package standin

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/textproto"
	"strconv"
	"strings"
	"sync"
)

// Mail is a mail server that accepts every message and keeps it.
type Mail struct {
	Host      string
	Port      int
	Authority []byte

	listener net.Listener
	mu       sync.Mutex
	messages []Message
}

// Message is one delivered mail: its recipients and its text with the headers.
type Message struct {
	To   []string
	Text string
}

// NewMail starts a mail server on a private address. It speaks TLS from the start.
func NewMail(ctx context.Context, host string) (*Mail, error) {
	if err := CheckAddress(host); err != nil {
		return nil, err
	}
	certificate, authority, err := selfSigned(host)
	if err != nil {
		return nil, err
	}
	plain, err := (&net.ListenConfig{}).Listen(ctx, "tcp", net.JoinHostPort(host, "0"))
	if err != nil {
		return nil, fmt.Errorf("stand-in: %w", err)
	}
	_, port, err := net.SplitHostPort(plain.Addr().String())
	if err != nil {
		return nil, errors.Join(err, plain.Close())
	}
	m := &Mail{Host: host, Authority: authority}
	if m.Port, err = strconv.Atoi(port); err != nil {
		return nil, errors.Join(err, plain.Close())
	}
	m.listener = tls.NewListener(plain, &tls.Config{Certificates: []tls.Certificate{certificate}, MinVersion: tls.VersionTLS12})
	go m.accept()
	return m, nil
}

// Close stops the mail server.
func (m *Mail) Close() error { return m.listener.Close() }

// Messages returns every message, oldest first.
func (m *Mail) Messages() []Message {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Message(nil), m.messages...)
}

func (m *Mail) accept() {
	for {
		connection, err := m.listener.Accept()
		if err != nil {
			return // Close ends it.
		}
		go m.converse(textproto.NewConn(connection))
	}
}

// mailAnswers has the answer to each command. Others get 250.
var mailAnswers = map[string]string{
	"EHLO": "250-stand-in\r\n250 AUTH PLAIN LOGIN", "AUTH": "235 signed in", "DATA": "354 go on", "QUIT": "221 bye",
}

func (m *Mail) converse(connection *textproto.Conn) {
	defer func() { _ = connection.Close() }()
	var recipients []string
	err := connection.PrintfLine("220 stand-in")
	for err == nil {
		var line string
		if line, err = connection.ReadLine(); err != nil {
			return
		}
		command, _, _ := strings.Cut(strings.ToUpper(line), " ")
		if recipient, ok := strings.CutPrefix(line, "RCPT TO:"); ok {
			recipients = append(recipients, strings.Trim(recipient, "<> "))
		}
		answer, known := mailAnswers[command]
		if !known {
			answer = "250 ok"
		}
		if err = connection.PrintfLine("%s", answer); err == nil && command == "DATA" {
			var message []byte
			if message, err = io.ReadAll(io.LimitReader(connection.DotReader(), maxBody)); err == nil {
				m.mu.Lock()
				m.messages = append(m.messages, Message{To: recipients, Text: string(message)})
				m.mu.Unlock()
				recipients = nil
				err = connection.PrintfLine("250 kept")
			}
		}
	}
}
