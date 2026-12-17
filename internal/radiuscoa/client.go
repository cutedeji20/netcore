// Package radiuscoa sends authenticated RADIUS Disconnect-Requests to NASes.
package radiuscoa

import (
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"time"
)

var ErrNAK = errors.New("radiuscoa: NAS rejected disconnect")

type Attributes struct {
	AcctSessionID string
	AcctUniqueID  string
}

type Client struct {
	Network string
	Timeout time.Duration
}

func (c Client) Disconnect(ctx context.Context, address string, secret []byte, attrs Attributes) error {
	if len(secret) == 0 || attrs.AcctSessionID == "" && attrs.AcctUniqueID == "" {
		return errors.New("radiuscoa: secret and session identity are required")
	}
	network := c.Network
	if network == "" {
		network = "udp"
	}
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	request := makePacket(secret, attrs)
	conn, err := (&net.Dialer{}).DialContext(ctx, network, address)
	if err != nil {
		return fmt.Errorf("radiuscoa: dial: %w", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))
	if _, err := conn.Write(request); err != nil {
		return fmt.Errorf("radiuscoa: write: %w", err)
	}
	response := make([]byte, 4096)
	n, err := conn.Read(response)
	if err != nil {
		return fmt.Errorf("radiuscoa: read: %w", err)
	}
	if n < 20 || response[1] != request[1] {
		return errors.New("radiuscoa: invalid response")
	}
	if response[0] == 42 {
		return ErrNAK
	}
	if response[0] != 41 {
		return fmt.Errorf("radiuscoa: unexpected response code %d", response[0])
	}
	if !verifyResponse(response[:n], request[4:20], secret) {
		return errors.New("radiuscoa: invalid response authenticator")
	}
	return nil
}

func makePacket(secret []byte, attrs Attributes) []byte {
	packet := make([]byte, 20, 128)
	packet[0], packet[1] = 40, byte(time.Now().UnixNano())
	_, _ = rand.Read(packet[4:20])
	add := func(t byte, value string) {
		if value == "" {
			return
		}
		raw := []byte(value)
		if len(raw) > 253 {
			raw = raw[:253]
		}
		packet = append(packet, t, byte(len(raw)+2))
		packet = append(packet, raw...)
	}
	add(44, attrs.AcctSessionID)
	add(50, attrs.AcctUniqueID)
	// MikroTik drops Disconnect-Requests without a Message-Authenticator when
	// require-message-auth is enabled on the RADIUS server profile.
	packet = append(packet, 80, 18)
	messageAuthenticatorOffset := len(packet)
	packet = append(packet, make([]byte, 16)...)
	binary.BigEndian.PutUint16(packet[2:4], uint16(len(packet)))
	h := hmac.New(md5.New, secret)
	h.Write(packet)
	copy(packet[messageAuthenticatorOffset:], h.Sum(nil))
	return packet
}

func verifyResponse(packet, requestAuthenticator, secret []byte) bool {
	if len(packet) < 20 {
		return false
	}
	h := md5.New()
	h.Write(packet[:4])
	h.Write(requestAuthenticator)
	h.Write(packet[20:])
	h.Write(secret)
	return subtle.ConstantTimeCompare(h.Sum(nil), packet[4:20]) == 1
}
