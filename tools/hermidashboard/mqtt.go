package hermidashboard

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	mqttDefaultKeepAlive   = 30 * time.Second
	mqttDefaultDialTimeout = 5 * time.Second
	mqttMaxPacketBytes     = 4 << 20 // 4 MiB safety cap

	mqttPacketConnect    = 1
	mqttPacketConnack    = 2
	mqttPacketPublish    = 3
	mqttPacketPuback     = 4
	mqttPacketSubscribe  = 8
	mqttPacketSuback     = 9
	mqttPacketPingreq    = 12
	mqttPacketPingresp   = 13
	mqttPacketDisconnect = 14
)

// MQTTConfig configures the minimal read-only MQTT 3.1.1 subscriber.
type MQTTConfig struct {
	Addr         string
	Username     string
	PasswordFile string
	ClientID     string
	BaseTopic    string
	KeepAlive    time.Duration
	DialTimeout  time.Duration
	OnMessage    func(topic string, payload []byte)
	OnStatus     func(connected bool)
}

func runMQTTSubscriber(ctx context.Context, cfg MQTTConfig) {
	if cfg.KeepAlive <= 0 {
		cfg.KeepAlive = mqttDefaultKeepAlive
	}
	if cfg.DialTimeout <= 0 {
		cfg.DialTimeout = mqttDefaultDialTimeout
	}
	if cfg.ClientID == "" {
		cfg.ClientID = fmt.Sprintf("hermi-dashboard-%d", os.Getpid())
	}
	cfg.BaseTopic = strings.Trim(strings.TrimSpace(cfg.BaseTopic), "/")
	if cfg.BaseTopic == "" {
		cfg.BaseTopic = "zigbee2mqtt"
	}

	backoff := time.Second
	const maxBackoff = 30 * time.Second
	var lastErr string

	for {
		if ctx.Err() != nil {
			if cfg.OnStatus != nil {
				cfg.OnStatus(false)
			}
			return
		}

		connectedOnce, err := runMQTTSession(ctx, cfg)
		if cfg.OnStatus != nil {
			cfg.OnStatus(false)
		}
		if ctx.Err() != nil {
			return
		}
		if connectedOnce {
			backoff = time.Second
			lastErr = ""
		}
		if err != nil {
			msg := err.Error()
			if msg != lastErr {
				log.Printf("mqtt subscriber (%s): %v", cfg.Addr, err)
				lastErr = msg
			}
		}

		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		backoff *= 2
		if backoff > maxBackoff {
			backoff = maxBackoff
		}
	}
}

func runMQTTSession(ctx context.Context, cfg MQTTConfig) (bool, error) {
	var password string
	if cfg.PasswordFile != "" {
		raw, err := os.ReadFile(cfg.PasswordFile)
		if err != nil {
			return false, fmt.Errorf("read password file: %w", err)
		}
		password = strings.TrimRight(string(raw), "\r\n")
	}

	dialer := &net.Dialer{Timeout: cfg.DialTimeout}
	conn, err := dialer.DialContext(ctx, "tcp", cfg.Addr)
	if err != nil {
		return false, fmt.Errorf("dial: %w", err)
	}

	done := make(chan struct{})
	defer close(done)
	defer func() { _ = conn.Close() }()

	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-done:
		}
	}()

	var writeMu sync.Mutex
	writePacket := func(pkt []byte) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = conn.SetWriteDeadline(time.Now().Add(cfg.DialTimeout))
		_, err := conn.Write(pkt)
		return err
	}

	reader := bufio.NewReaderSize(conn, 16*1024)

	connectPkt := encodeMQTTConnect(cfg.ClientID, cfg.Username, password, uint16(cfg.KeepAlive/time.Second))
	if err := writePacket(connectPkt); err != nil {
		return false, fmt.Errorf("send CONNECT: %w", err)
	}

	_ = conn.SetReadDeadline(time.Now().Add(cfg.DialTimeout))
	pktType, _, body, err := readMQTTPacket(reader)
	if err != nil {
		return false, fmt.Errorf("read CONNACK: %w", err)
	}
	if pktType != mqttPacketConnack || len(body) != 2 {
		return false, fmt.Errorf("unexpected CONNACK: type=%d len=%d", pktType, len(body))
	}
	if body[1] != 0 {
		return false, fmt.Errorf("broker rejected CONNECT: code=%d", body[1])
	}

	subTopic := cfg.BaseTopic + "/#"
	const subPacketID uint16 = 1
	if err := writePacket(encodeMQTTSubscribe(subPacketID, subTopic, 0)); err != nil {
		return false, fmt.Errorf("send SUBSCRIBE: %w", err)
	}

	_ = conn.SetReadDeadline(time.Now().Add(cfg.DialTimeout))
	pktType, _, body, err = readMQTTPacket(reader)
	if err != nil {
		return false, fmt.Errorf("read SUBACK: %w", err)
	}
	if pktType != mqttPacketSuback || len(body) < 3 {
		return false, fmt.Errorf("unexpected SUBACK: type=%d len=%d", pktType, len(body))
	}
	if binary.BigEndian.Uint16(body[0:2]) != subPacketID {
		return false, fmt.Errorf("SUBACK packet id mismatch")
	}
	if body[2] == 0x80 {
		return false, fmt.Errorf("broker rejected subscription to %s", subTopic)
	}

	if cfg.OnStatus != nil {
		cfg.OnStatus(true)
	}

	pingInterval := cfg.KeepAlive / 2
	if pingInterval < time.Second {
		pingInterval = time.Second
	}
	go func() {
		ticker := time.NewTicker(pingInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-done:
				return
			case <-ticker.C:
				if err := writePacket([]byte{mqttPacketPingreq << 4, 0}); err != nil {
					_ = conn.Close()
					return
				}
			}
		}
	}()

	readTimeout := cfg.KeepAlive * 2
	if readTimeout < 5*time.Second {
		readTimeout = 5 * time.Second
	}

	for {
		_ = conn.SetReadDeadline(time.Now().Add(readTimeout))
		pktType, flags, body, err := readMQTTPacket(reader)
		if err != nil {
			if ctx.Err() != nil {
				_ = writePacket([]byte{mqttPacketDisconnect << 4, 0})
			}
			return true, err
		}

		switch pktType {
		case mqttPacketPublish:
			qos := (flags >> 1) & 0x03
			topic, rest, ok := decodeMQTTString(body)
			if !ok {
				continue
			}
			if qos > 0 {
				if len(rest) < 2 {
					continue
				}
				pktID := binary.BigEndian.Uint16(rest[0:2])
				rest = rest[2:]
				if qos == 1 {
					ack := make([]byte, 4)
					ack[0] = mqttPacketPuback << 4
					ack[1] = 2
					binary.BigEndian.PutUint16(ack[2:4], pktID)
					if err := writePacket(ack); err != nil {
						return true, err
					}
				}
			}
			if cfg.OnMessage != nil {
				payload := make([]byte, len(rest))
				copy(payload, rest)
				cfg.OnMessage(topic, payload)
			}
		case mqttPacketPingresp, mqttPacketSuback:
		default:
		}
	}
}

func encodeMQTTConnect(clientID, username, password string, keepAliveSec uint16) []byte {
	var flags byte = 0x02 // CleanSession
	var payload []byte
	payload = appendMQTTString(payload, clientID)
	if username != "" {
		flags |= 0x80
		payload = appendMQTTString(payload, username)
		if password != "" {
			flags |= 0x40
			payload = appendMQTTString(payload, password)
		}
	}

	varHeader := make([]byte, 10)
	copy(varHeader[0:6], []byte{0x00, 0x04, 'M', 'Q', 'T', 'T'})
	varHeader[6] = 0x04 // MQTT 3.1.1
	varHeader[7] = flags
	binary.BigEndian.PutUint16(varHeader[8:10], keepAliveSec)

	remLen := len(varHeader) + len(payload)
	out := make([]byte, 0, 1+4+remLen)
	out = append(out, mqttPacketConnect<<4)
	out = appendMQTTRemainingLength(out, remLen)
	out = append(out, varHeader...)
	out = append(out, payload...)
	return out
}

func encodeMQTTSubscribe(packetID uint16, topic string, qos byte) []byte {
	body := make([]byte, 2, 2+2+len(topic)+1)
	binary.BigEndian.PutUint16(body[0:2], packetID)
	body = appendMQTTString(body, topic)
	body = append(body, qos)

	out := make([]byte, 0, 1+4+len(body))
	out = append(out, (mqttPacketSubscribe<<4)|0x02)
	out = appendMQTTRemainingLength(out, len(body))
	out = append(out, body...)
	return out
}

func appendMQTTString(dst []byte, s string) []byte {
	dst = append(dst, byte(len(s)>>8), byte(len(s)))
	return append(dst, s...)
}

func decodeMQTTString(src []byte) (string, []byte, bool) {
	if len(src) < 2 {
		return "", nil, false
	}
	n := int(binary.BigEndian.Uint16(src[0:2]))
	if len(src)-2 < n {
		return "", nil, false
	}
	return string(src[2 : 2+n]), src[2+n:], true
}

func appendMQTTRemainingLength(dst []byte, n int) []byte {
	for {
		encoded := byte(n % 128)
		n /= 128
		if n > 0 {
			encoded |= 0x80
		}
		dst = append(dst, encoded)
		if n == 0 {
			break
		}
	}
	return dst
}

func readMQTTPacket(r *bufio.Reader) (byte, byte, []byte, error) {
	header, err := r.ReadByte()
	if err != nil {
		return 0, 0, nil, err
	}
	pktType := header >> 4
	flags := header & 0x0f

	remLen, err := readMQTTRemainingLength(r)
	if err != nil {
		return 0, 0, nil, err
	}
	if remLen > mqttMaxPacketBytes {
		return 0, 0, nil, fmt.Errorf("mqtt packet too large: %d bytes", remLen)
	}

	body := make([]byte, remLen)
	if remLen > 0 {
		if _, err := io.ReadFull(r, body); err != nil {
			return 0, 0, nil, err
		}
	}
	return pktType, flags, body, nil
}

func readMQTTRemainingLength(r *bufio.Reader) (int, error) {
	multiplier := 1
	value := 0
	for i := 0; i < 4; i++ {
		b, err := r.ReadByte()
		if err != nil {
			return 0, err
		}
		value += int(b&0x7f) * multiplier
		if b&0x80 == 0 {
			return value, nil
		}
		multiplier *= 128
	}
	return 0, errors.New("malformed mqtt remaining length")
}
