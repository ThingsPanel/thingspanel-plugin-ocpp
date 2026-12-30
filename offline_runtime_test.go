package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	sdk "github.com/thingspanel/device-connector-sdk-go"
)

type monitorToken struct {
	err    error
	onWait func()
}

func (monitorToken) Wait() bool { return true }
func (t monitorToken) WaitTimeout(time.Duration) bool {
	if t.onWait != nil {
		t.onWait()
	}
	return true
}
func (monitorToken) Done() <-chan struct{} { ch := make(chan struct{}); close(ch); return ch }
func (t monitorToken) Error() error        { return t.err }

type monitorPublication struct {
	topic string
	data  []byte
}
type monitorMQTT struct {
	mqtt.Client
	sent            []monitorPublication
	failTelemetry   bool
	onTelemetryWait func()
	onConnected     func()
}

func (m *monitorMQTT) IsConnected() bool {
	if m.onConnected != nil {
		m.onConnected()
	}
	return true
}
func (m *monitorMQTT) Disconnect(uint) {}
func (m *monitorMQTT) Publish(topic string, _ byte, _ bool, payload interface{}) mqtt.Token {
	b, ok := payload.([]byte)
	if !ok {
		panic("unexpected payload")
	}
	m.sent = append(m.sent, monitorPublication{topic, append([]byte(nil), b...)})
	if m.failTelemetry && topic == "devices/telemetry" {
		return monitorToken{err: errors.New("simulated broker refusal")}
	}
	if topic == "devices/telemetry" {
		return monitorToken{onWait: m.onTelemetryWait}
	}
	return monitorToken{}
}

func TestOCPP16MonitoringDoesNotRepublishCachedReadings(t *testing.T) {
	_, srv, cfg := testBridge(t)
	ctx := context.Background()
	h := newHandler(sdk.ConnectorInfo{ServiceIdentifier: "ocpp", MQTTBroker: "synthetic-mock-only"})
	cfg["remote_id"] = "CP16"
	if e := h.OnDeviceAdd(ctx, sdk.DeviceAddRequest{DeviceID: "dev-fixture", DeviceConfig: cfg, AccessToken: "fixture-only"}); e != nil {
		t.Fatal(e)
	}
	recorder := &monitorMQTT{}
	h.clients["dev-fixture"] = recorder
	c := dialTest(t, srv, "CP16", "ocpp1.6")
	boot := func() {
		r := exchange(t, c, []any{2, "boot", "BootNotification", map[string]any{"chargePointVendor": "SyntheticFixture", "chargePointModel": "Generic1.6J"}})
		if r[0] != float64(3) {
			t.Fatal(r)
		}
	}
	heartbeat := func(id string) {
		r := exchange(t, c, []any{2, id, "Heartbeat", map[string]any{}})
		if r[0] != float64(3) {
			t.Fatal(r)
		}
	}
	meter := func(id, ts, value string) {
		r := exchange(t, c, []any{2, id, "MeterValues", map[string]any{"connectorId": 1, "meterValue": []any{map[string]any{"timestamp": ts, "sampledValue": []any{map[string]any{"value": value, "unit": "W", "measurand": "Power.Active.Import"}}}}}})
		if r[0] != float64(3) {
			t.Fatal(r)
		}
	}
	assert := func(status string, want *float64) {
		t.Helper()
		recorder.sent = nil
		h.publishTelemetry(ctx)
		statuses, measurements := 0, 0
		for _, p := range recorder.sent {
			switch {
			case p.topic == "devices/status/dev-fixture":
				statuses++
				if string(p.data) != status {
					t.Fatalf("status %q expected %s", p.data, status)
				}
			case p.topic == "devices/telemetry":
				if status == "0" {
					t.Fatal("disconnected station emitted telemetry")
				}
				var values map[string]any
				if e := json.Unmarshal(p.data, &values); e != nil {
					t.Fatal(e)
				}
				for k, v := range values {
					if strings.Contains(k, "/meter/") && strings.HasSuffix(k, "/value") {
						measurements++
						if want == nil || v != *want {
							t.Fatalf("cached or wrong reading emitted %v", values)
						}
					}
				}
			default:
				t.Fatal("unexpected publication", p.topic)
			}
		}
		if statuses != 1 {
			t.Fatalf("missing status %v", recorder.sent)
		}
		if want == nil && measurements != 0 || want != nil && measurements != 1 {
			t.Fatalf("measurement count %d", measurements)
		}
	}
	first, second := float64(7200), float64(5000)
	boot()
	heartbeat("hb1")
	meter("m1", "2026-12-26T01:01:00Z", "7200")
	assert("1", &first)
	// Poll again with identical cache and after real heartbeat: no new meter event.
	assert("1", nil)
	heartbeat("hb2")
	assert("1", nil)
	if r := exchange(t, c, []any{2, "s1", "StatusNotification", map[string]any{"connectorId": 1, "status": "Available", "errorCode": "NoError", "timestamp": "2026-12-26T01:01:30Z"}}); r[0] != float64(3) {
		t.Fatal(r)
	}
	assert("1", nil)
	found := false
	for _, p := range recorder.sent {
		if p.topic == "devices/telemetry" {
			var values map[string]any
			if json.Unmarshal(p.data, &values) != nil {
				t.Fatal("invalid status data")
			}
			if values["connector/1/status"] == "Available" {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("fresh connector status event lost")
	}
	assert("1", nil)
	c.Close()
	until := time.Now().Add(2 * time.Second)
	for {
		rows, e := Collect(ctx, cfg)
		if e != nil {
			t.Fatal(e)
		}
		if rows["CP16"]["connected"] == false {
			if rows["CP16"]["connector/1/meter/Power.Active.Import/all/Outlet/Sample.Periodic/W/value"] != first {
				t.Fatal("diagnostic cache lost")
			}
			break
		}
		if time.Now().After(until) {
			t.Fatal("disconnect not observed")
		}
		time.Sleep(10 * time.Millisecond)
	}
	assert("0", nil)
	assert("0", nil)
	c = dialTest(t, srv, "CP16", "ocpp1.6")
	boot()
	heartbeat("hb3")
	assert("1", nil)
	// Delayed replay of previous sample on a new connection cannot create fresh history.
	meter("replay", "2026-12-26T01:01:00Z", "7200")
	assert("1", nil)
	meter("m2", "2026-12-26T01:02:00Z", "5000")
	assert("1", &second)
	assert("1", nil)
}

func TestOCPP16OfflineSnapshotPublishesOnlyStatus(t *testing.T) {
	_, srv, cfg := testBridge(t)
	ctx := context.Background()
	h := newHandler(sdk.ConnectorInfo{ServiceIdentifier: "ocpp", MQTTBroker: "synthetic-mock-only"})
	cfg["remote_id"] = "CP16"
	if e := h.OnDeviceAdd(ctx, sdk.DeviceAddRequest{DeviceID: "dev-fixture", DeviceConfig: cfg, AccessToken: "fixture-only"}); e != nil {
		t.Fatal(e)
	}
	recorder := &monitorMQTT{}
	h.clients["dev-fixture"] = recorder
	c := dialTest(t, srv, "CP16", "ocpp1.6")
	for _, frame := range []any{
		[]any{2, "boot", "BootNotification", map[string]any{"chargePointVendor": "SyntheticFixture", "chargePointModel": "Generic1.6J"}},
		[]any{2, "meter", "MeterValues", map[string]any{"connectorId": 0, "meterValue": []any{map[string]any{"timestamp": "2026-12-26T01:01:00Z", "sampledValue": []any{map[string]any{"value": "7", "unit": "W", "measurand": "Power.Active.Import"}}}}}},
	} {
		if r := exchange(t, c, frame); r[0] != float64(3) {
			t.Fatal(r)
		}
	}
	c.Close()
	until := time.Now().Add(2 * time.Second)
	for {
		rows, e := Collect(ctx, cfg)
		if e != nil {
			t.Fatal(e)
		}
		if rows["CP16"]["connected"] == false {
			break
		}
		if time.Now().After(until) {
			t.Fatal("disconnect not observed")
		}
		time.Sleep(10 * time.Millisecond)
	}
	h.publishTelemetry(ctx)
	if len(recorder.sent) != 1 || recorder.sent[0].topic != "devices/status/dev-fixture" || string(recorder.sent[0].data) != "0" {
		t.Fatalf("offline publication must be status-only, got %v", recorder.sent)
	}
}

func TestOCPP16FreshPerDimensionAndFailedPublishRetry(t *testing.T) {
	data := map[string]any{"connected": true, "heartbeat_at": "2026-12-26T01:00:00Z", "connector/1/meter/P/all/Outlet/Sample.Periodic/W/timestamp": "2026-12-26T01:01:00Z", "connector/1/meter/P/all/Outlet/Sample.Periodic/W/value": float64(10), "connector/1/meter/P/all/Outlet/Sample.Periodic/W/unit": "W", "connector/1/meter/V/all/Outlet/Sample.Periodic/V/timestamp": "2026-12-26T01:02:00Z", "connector/1/meter/V/all/Outlet/Sample.Periodic/V/value": float64(230), "connector/1/meter/V/all/Outlet/Sample.Periodic/V/unit": "V"}
	old, _ := time.Parse(time.RFC3339Nano, "2026-12-26T01:01:00Z")
	pkey := "connector/1/meter/P/all/Outlet/Sample.Periodic/W/timestamp"
	next, marks := freshObservation(data, map[string]time.Time{pkey: old})
	if _, ok := next["connector/1/meter/P/all/Outlet/Sample.Periodic/W/value"]; ok {
		t.Fatal("stale power mixed into fresh voltage")
	}
	if next["connector/1/meter/V/all/Outlet/Sample.Periodic/V/value"] != float64(230) || len(marks) != 2 {
		t.Fatalf("new dimension missing %v %v", next, marks)
	}
	_, srv, cfg := testBridge(t)
	ctx := context.Background()
	cfg["remote_id"] = "CP16"
	h := newHandler(sdk.ConnectorInfo{ServiceIdentifier: "ocpp", MQTTBroker: "synthetic-mock-only"})
	if e := h.OnDeviceAdd(ctx, sdk.DeviceAddRequest{DeviceID: "dev-fixture", DeviceConfig: cfg, AccessToken: "fixture-only"}); e != nil {
		t.Fatal(e)
	}
	recorder := &monitorMQTT{failTelemetry: true}
	h.clients["dev-fixture"] = recorder
	c := dialTest(t, srv, "CP16", "ocpp1.6")
	for _, frame := range []any{
		[]any{2, "boot", "BootNotification", map[string]any{"chargePointVendor": "SyntheticFixture", "chargePointModel": "Generic1.6J"}},
		[]any{2, "meter", "MeterValues", map[string]any{"connectorId": 0, "meterValue": []any{map[string]any{"timestamp": "2026-12-26T01:01:00Z", "sampledValue": []any{map[string]any{"value": "7", "unit": "W", "measurand": "Power.Active.Import"}}}}}},
	} {
		if r := exchange(t, c, frame); r[0] != float64(3) {
			t.Fatal(r)
		}
	}
	h.publishTelemetry(ctx)
	if len(h.observations["dev-fixture"]) != 0 || len(recorder.sent) != 2 || recorder.sent[1].topic != "devices/status/dev-fixture" {
		t.Fatal("failed sample advanced watermark or lost independent status")
	}
	recorder.failTelemetry = false
	recorder.sent = nil
	h.publishTelemetry(ctx)
	if len(h.observations["dev-fixture"]) != 1 || len(recorder.sent) != 2 {
		t.Fatal("failed sample was not retried")
	}
	recorder.sent = nil
	h.publishTelemetry(ctx)
	if len(recorder.sent) != 1 || recorder.sent[0].topic != "devices/status/dev-fixture" {
		t.Fatal("confirmed sample replayed")
	}
}

func TestOCPP16BindingOrContextChangeDuringPublication(t *testing.T) {
	for _, mode := range []string{"unbind after telemetry", "rotate after telemetry", "cancel after telemetry", "config change after telemetry", "cancel before connected telemetry", "cancel before offline status"} {
		t.Run(mode, func(t *testing.T) {
			_, srv, cfg := testBridge(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			cfg["remote_id"] = "CP16"
			h := newHandler(sdk.ConnectorInfo{ServiceIdentifier: "ocpp", MQTTBroker: "synthetic-mock-only"})
			if e := h.OnDeviceAdd(ctx, sdk.DeviceAddRequest{DeviceID: "dev-fixture", DeviceConfig: cfg, AccessToken: "fixture-only"}); e != nil {
				t.Fatal(e)
			}
			recorder := &monitorMQTT{}
			h.clients["dev-fixture"] = recorder
			c := dialTest(t, srv, "CP16", "ocpp1.6")
			for _, frame := range []any{
				[]any{2, "boot", "BootNotification", map[string]any{"chargePointVendor": "SyntheticFixture", "chargePointModel": "Generic1.6J"}},
				[]any{2, "meter", "MeterValues", map[string]any{"connectorId": 0, "meterValue": []any{map[string]any{"timestamp": "2026-12-26T01:01:00Z", "sampledValue": []any{map[string]any{"value": "7", "unit": "W", "measurand": "Power.Active.Import"}}}}}},
			} {
				if r := exchange(t, c, frame); r[0] != float64(3) {
					t.Fatal(r)
				}
			}
			if mode == "cancel before offline status" {
				c.Close()
				deadline := time.Now().Add(2 * time.Second)
				for {
					rows, e := Collect(ctx, cfg)
					if e != nil {
						t.Fatal(e)
					}
					if rows["CP16"]["connected"] == false {
						break
					}
					if time.Now().After(deadline) {
						t.Fatal("disconnect not observed")
					}
					time.Sleep(10 * time.Millisecond)
				}
			}
			if strings.HasPrefix(mode, "cancel before") {
				recorder.onConnected = cancel
			} else {
				recorder.onTelemetryWait = func() {
					switch mode {
					case "unbind after telemetry":
						if e := h.OnDeviceDelete(ctx, sdk.DeviceDeleteRequest{DeviceID: "dev-fixture"}); e != nil {
							t.Fatal(e)
						}
					case "rotate after telemetry":
						if e := h.OnDeviceAdd(ctx, sdk.DeviceAddRequest{DeviceID: "dev-fixture", DeviceConfig: cfg, AccessToken: "rotated-fixture"}); e != nil {
							t.Fatal(e)
						}
					case "config change after telemetry":
						changed := clone(cfg)
						changed["remote_id"] = "other"
						if e := h.OnConfigUpdate(ctx, sdk.ConfigUpdateRequest{DeviceID: "dev-fixture", DeviceConfig: changed}); e != nil {
							t.Fatal(e)
						}
					case "cancel after telemetry":
						cancel()
					}
				}
			}
			h.publishTelemetry(ctx)
			if strings.HasPrefix(mode, "cancel before") {
				if len(recorder.sent) != 0 {
					t.Fatal("published after context canceled")
				}
			} else {
				if len(recorder.sent) != 1 || recorder.sent[0].topic != "devices/telemetry" {
					t.Fatal("unexpected status after binding/cancellation change")
				}
			}
			if len(h.observations["dev-fixture"]) != 0 {
				t.Fatal("stale or canceled sample advanced watermark")
			}
		})
	}
}
