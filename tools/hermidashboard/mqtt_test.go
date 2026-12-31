package hermidashboard

import (
	"bufio"
	"context"
	"encoding/binary"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func encodeTestPublish(topic string, payload []byte, qos byte, packetID uint16) []byte {
	var body []byte
	body = appendMQTTString(body, topic)
	if qos > 0 {
		id := make([]byte, 2)
		binary.BigEndian.PutUint16(id, packetID)
		body = append(body, id...)
	}
	body = append(body, payload...)

	out := make([]byte, 0, 1+4+len(body))
	out = append(out, (mqttPacketPublish<<4)|(qos<<1))
	out = appendMQTTRemainingLength(out, len(body))
	out = append(out, body...)
	return out
}

func TestMQTTSubscriberAuthLargePayloadAndReconnect(t *testing.T) {
	pwFile := filepath.Join(t.TempDir(), "pw")
	if err := os.WriteFile(pwFile, []byte("secret-pw\n"), 0o600); err != nil {
		t.Fatalf("write pw file: %v", err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() { _ = ln.Close() }()

	largePayload := strings.Repeat("a", 20*1024)
	mediumPayload := strings.Repeat("b", 300)

	var (
		mu       sync.Mutex
		sessions int
		gotUser  string
		gotPass  string
		gotSub   string
		gotAck   uint16
		gotPing  bool
		msgs     = make(chan string, 10)
		statuses = make(chan bool, 10)
	)

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			sessions++
			sessNum := sessions
			mu.Unlock()

			go func(c net.Conn, num int) {
				defer func() { _ = c.Close() }()
				r := bufio.NewReader(c)

				// CONNECT
				pktType, _, body, err := readMQTTPacket(r)
				if err != nil || pktType != mqttPacketConnect {
					return
				}
				rest := body[10:]
				_, rest, ok := decodeMQTTString(rest) // clientID
				if !ok {
					return
				}
				user, rest, ok := decodeMQTTString(rest)
				if !ok {
					return
				}
				pass, _, ok := decodeMQTTString(rest)
				if !ok {
					return
				}
				mu.Lock()
				gotUser = user
				gotPass = pass
				mu.Unlock()

				_, _ = c.Write([]byte{mqttPacketConnack << 4, 2, 0, 0})

				// SUBSCRIBE
				pktType, _, body, err = readMQTTPacket(r)
				if err != nil || pktType != mqttPacketSubscribe {
					return
				}
				pktID := binary.BigEndian.Uint16(body[0:2])
				topic, _, ok := decodeMQTTString(body[2:])
				if !ok {
					return
				}
				mu.Lock()
				gotSub = topic
				mu.Unlock()

				suback := []byte{mqttPacketSuback << 4, 3, byte(pktID >> 8), byte(pktID), 0}
				_, _ = c.Write(suback)

				if num == 1 {
					// Send QoS 0 medium (>127B) and QoS 1 large (>16KB) frames, then drop.
					_, _ = c.Write(encodeTestPublish("zigbee2mqtt/sensor1", []byte(mediumPayload), 0, 0))
					_, _ = c.Write(encodeTestPublish("zigbee2mqtt/bridge/devices", []byte(largePayload), 1, 77))

					// Expect PUBACK for QoS 1 message and PINGREQ from keepalive.
					deadline := time.Now().Add(3 * time.Second)
					_ = c.SetReadDeadline(deadline)
					for i := 0; i < 2; i++ {
						pt, _, pb, err := readMQTTPacket(r)
						if err != nil {
							break
						}
						if pt == mqttPacketPuback && len(pb) == 2 {
							mu.Lock()
							gotAck = binary.BigEndian.Uint16(pb)
							mu.Unlock()
						}
						if pt == mqttPacketPingreq {
							mu.Lock()
							gotPing = true
							mu.Unlock()
							_, _ = c.Write([]byte{mqttPacketPingresp << 4, 0})
						}
					}
					return
				}

				// Session 2: prove reconnect works.
				_, _ = c.Write(encodeTestPublish("zigbee2mqtt/sensor2", []byte(`{"soil_moisture":55}`), 0, 0))
				time.Sleep(200 * time.Millisecond)
			}(conn, sessNum)
		}
	}()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go runMQTTSubscriber(ctx, MQTTConfig{
		Addr:         ln.Addr().String(),
		Username:     "dashboard",
		PasswordFile: pwFile,
		ClientID:     "test-client",
		BaseTopic:    "zigbee2mqtt",
		KeepAlive:    2 * time.Second,
		DialTimeout:  2 * time.Second,
		OnMessage: func(topic string, payload []byte) {
			msgs <- topic + ":" + string(rune(len(payload)))
			if len(payload) == 20 {
				msgs <- topic + "=" + string(payload)
			}
			if topic == "zigbee2mqtt/sensor1" && len(payload) != len(mediumPayload) {
				t.Errorf("medium payload len = %d, want %d", len(payload), len(mediumPayload))
			}
			if topic == "zigbee2mqtt/bridge/devices" && len(payload) != len(largePayload) {
				t.Errorf("large payload len = %d, want %d", len(payload), len(largePayload))
			}
		},
		OnStatus: func(connected bool) {
			select {
			case statuses <- connected:
			default:
			}
		},
	})

	deadline := time.After(6 * time.Second)
	sawReconnect := false
	for !sawReconnect {
		select {
		case m := <-msgs:
			if m == `zigbee2mqtt/sensor2={"soil_moisture":55}` {
				sawReconnect = true
			}
		case <-deadline:
			t.Fatalf("timed out waiting for reconnect message")
		}
	}
	cancel()

	mu.Lock()
	defer mu.Unlock()
	if gotUser != "dashboard" || gotPass != "secret-pw" {
		t.Fatalf("unexpected credentials: user=%q pass=%q", gotUser, gotPass)
	}
	if gotSub != "zigbee2mqtt/#" {
		t.Fatalf("unexpected subscription: %q", gotSub)
	}
	if gotAck != 77 {
		t.Fatalf("expected PUBACK for packet id 77, got %d", gotAck)
	}
	if !gotPing {
		t.Fatalf("expected PINGREQ keepalive frame")
	}
	if sessions < 2 {
		t.Fatalf("expected at least 2 sessions (reconnect), got %d", sessions)
	}
}
