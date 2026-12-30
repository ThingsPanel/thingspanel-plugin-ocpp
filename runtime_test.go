package main

import (
	"context"
	"encoding/json"
	"fmt"
	mqtt "github.com/eclipse/paho.mqtt.golang"
	sdk "github.com/thingspanel/device-connector-sdk-go"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type ownerLab struct {
	mu       sync.Mutex
	rows     []map[string]any
	status   int
	requests int
	owner    ownerConfig
	h        *handler
}

const labRef = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func newOwnerLab(t *testing.T, cfg map[string]any, recorder *monitorMQTT) *ownerLab {
	t.Helper()
	o, e := parseOwner("tenant-fixture", labRef, "local-test", "CP16", "ocpp1.6", value(cfg, "bridge_url"), value(cfg, "api_token"), true)
	if e != nil {
		t.Fatal(e)
	}
	l := &ownerLab{owner: o, status: 200}
	l.rows = []map[string]any{l.access(true, "fixture-only")}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/plugin/service/access/list" || r.Header.Get("Authorization") != "Bearer lab-runtime" {
			t.Error("wrong SDK authorization")
			w.WriteHeader(401)
			return
		}
		l.mu.Lock()
		defer l.mu.Unlock()
		l.requests++
		w.WriteHeader(l.status)
		if l.status != 200 {
			return
		}
		fmt.Fprintf(w, `{"data":%s}`, marshal(l.rows))
	}))
	t.Cleanup(srv.Close)
	info := sdk.ConnectorInfo{ServiceIdentifier: "ocpp", InstanceID: "ocpp-fixture", RuntimeToken: "lab-runtime", BackendURL: srv.URL, MQTTBroker: "fixture-only"}
	l.h = newHandler(info, o)
	l.h.platform = sdk.NewPlatformClient(info, nil)
	if recorder != nil {
		l.h.connectOverride = func(s scope) mqtt.Client {
			if s.id != "dev-fixture" {
				t.Fatal("foreign MQTT device")
			}
			if recorder.onConnected != nil {
				recorder.onConnected()
			}
			return recorder
		}
	}
	return l
}
func (l *ownerLab) access(bound bool, token string) map[string]any {
	id := "access-fixture"
	a := map[string]any{"id": id, "tenant_id": l.owner.tenant, "service_plugin_id": "service-fixture", "voucher": marshal(map[string]any{"owner_reference": labRef, "own_device_authorized": true}), "devices": []any{}}
	if bound {
		a["devices"] = []any{map[string]any{"id": "dev-fixture", "tenant_id": l.owner.tenant, "service_access_id": id, "device_number": actualNumber(l.owner.tenant, id, l.owner.external), "is_enabled": "enabled", "activate_flag": "active", "protocol_config": marshal(map[string]string{"remote_id": l.owner.remote, "device_number": l.owner.external}), "voucher": marshal(map[string]string{"username": token, "password": "fixture-password"})}}
	}
	return a
}
func (l *ownerLab) set(bound bool, token string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.rows = []map[string]any{l.access(bound, token)}
}
func (l *ownerLab) reject(status int) { l.mu.Lock(); defer l.mu.Unlock(); l.status = status }
func (l *ownerLab) list(ctx context.Context, t *testing.T) sdk.DeviceListResponse {
	t.Helper()
	r, e := l.h.ListDevices(ctx, sdk.DeviceListRequest{Voucher: marshal(map[string]any{"owner_reference": labRef, "own_device_authorized": true})})
	if e != nil {
		t.Fatal(e)
	}
	return r
}
func TestOwnerBindingLifecycle(t *testing.T) {
	_, srv, cfg := testBridge(t)
	ctx := context.Background()
	c := dialTest(t, srv, "CP16", "ocpp1.6")
	if r := exchange(t, c, []any{2, "boot", "BootNotification", map[string]any{"chargePointVendor": "Synthetic", "chargePointModel": "Fixture"}}); r[0] != float64(3) {
		t.Fatal(r)
	}
	rec := &monitorMQTT{}
	l := newOwnerLab(t, cfg, rec)
	h := l.h
	l.set(false, "")
	// Callbacks cannot establish binding or perform arbitrary network.
	h.OnDeviceAdd(ctx, sdk.DeviceAddRequest{DeviceID: "foreign", DeviceConfig: map[string]any{"bridge_url": "https://example.invalid", "api_token": "wrong"}, AccessToken: "bad"})
	if len(l.list(ctx, t).List) != 0 || len(rec.sent) != 0 {
		t.Fatal("unauthenticated callback changed authority")
	}
	if _, e := h.ListDevices(ctx, sdk.DeviceListRequest{Voucher: marshal(map[string]any{"bridge_url": "https://example.invalid", "api_token": "wrong"})}); e == nil {
		t.Fatal("legacy arbitrary voucher accepted")
	}
	h.reconcileAndPoll(ctx)
	resp := l.list(ctx, t)
	if len(resp.List) != 1 || resp.Total != 1 {
		t.Fatal("authorized cache missing")
	}
	b, _ := json.Marshal(resp)
	if strings.Contains(string(b), "CP16") || strings.Contains(string(b), testToken) || strings.Contains(string(b), srv.URL) || strings.Contains(string(b), labRef) {
		t.Fatal("cache leaked owner secret or station")
	}
	l.set(true, "fixture-only")
	h.reconcileAndPoll(ctx)
	if h.current.id != "dev-fixture" || len(rec.sent) == 0 {
		t.Fatal("actual owner binding not selected")
	}
	l.reject(503)
	h.reconcileAndPoll(ctx)
	if h.current.access != "" || len(l.list(ctx, t).List) != 0 || h.client != nil {
		t.Fatal("non-auth failure retained authorization")
	}
	l.reject(200)
	l.set(false, "")
	h.reconcileAndPoll(ctx)
	if h.current.access != "" || len(l.list(ctx, t).List) != 0 {
		t.Fatal("unbound access polled or cached")
	}
}
func TestOwnerScopeRejectsForeignAndAmbiguous(t *testing.T) {
	_, srv, cfg := testBridge(t)
	_ = srv
	for _, name := range []string{"foreign tenant", "duplicate access", "foreign device", "wrong ID", "wrong external", "inactive", "disabled", "extra station", "copied ref only", "legacy voucher", "duplicate voucher key"} {
		t.Run(name, func(t *testing.T) {
			l := newOwnerLab(t, cfg, nil)
			a := l.access(true, "fixture-only")
			d := a["devices"].([]any)[0].(map[string]any)
			switch name {
			case "foreign tenant", "copied ref only":
				a["tenant_id"] = "tenant-other"
			case "duplicate access":
				l.rows = []map[string]any{a, a}
			case "foreign device":
				d["tenant_id"] = "tenant-other"
			case "wrong ID":
				d["service_access_id"] = "wrong"
			case "wrong external":
				d["device_number"] = "wrong"
			case "inactive":
				d["activate_flag"] = "inactive"
			case "disabled":
				d["is_enabled"] = "disabled"
			case "extra station":
				a["devices"] = []any{d, d}
			case "legacy voucher":
				a["voucher"] = marshal(map[string]any{"owner_reference": labRef, "own_device_authorized": true, "api_token": "wrong"})
			case "duplicate voucher key":
				a["voucher"] = fmt.Sprintf(`{"owner_reference":"%s","owner_reference":"%s","own_device_authorized":true}`, labRef, labRef)
			}
			if name != "duplicate access" {
				l.rows = []map[string]any{a}
			}
			s, e := l.h.fetch(context.Background())
			if e == nil && s.access != "" {
				t.Fatal("unauthorized or ambiguous scope returned")
			}
		})
	}
}
func TestOwnerPrivateOriginAndOneStation(t *testing.T) {
	_, srv, cfg := testBridge(t)
	base := value(cfg, "bridge_url")
	for _, origin := range []string{"http://example.invalid:9220", "http://8.8.8.8:9220", "http://127.0.0.1:9220", "http://192.168.1.2", "http://192.168.1.2:9220/path", "http://192.168.1.2:9220?secret=x", "http://user:pass@192.168.1.2:9220"} {
		if _, e := parseOwner("tenant-fixture", labRef, "local-test", "CP16", "ocpp1.6", origin, testToken, false); e == nil {
			t.Fatalf("unsafe origin accepted %s", origin)
		}
	}
	if _, e := parseOwner("tenant-fixture", labRef, "local-test", "CP16", "ocpp1.6", "http://192.168.1.2:9220", testToken, false); e != nil {
		t.Fatal(e)
	}
	if _, e := parseOwner("tenant-fixture", labRef, "local-test", "CP16", "ocpp1.6", base, testToken, true); e != nil {
		t.Fatal(e)
	}
	for _, id := range []string{"CP16", "CP201"} {
		c := dialTest(t, srv, id, "ocpp1.6")
		if r := exchange(t, c, []any{2, "boot", "BootNotification", map[string]any{"chargePointVendor": "Synthetic", "chargePointModel": "Fixture"}}); r[0] != float64(3) {
			t.Fatal(r)
		}
	}
	rec := &monitorMQTT{}
	l := newOwnerLab(t, cfg, rec)
	l.h.reconcileAndPoll(context.Background())
	if len(rec.sent) != 0 || l.h.current.access != "" {
		t.Fatal("global bearer bridge with multiple stations accepted")
	}
}
func TestOwnerAuthDenialAndCacheExpiry(t *testing.T) {
	_, srv, cfg := testBridge(t)
	c := dialTest(t, srv, "CP16", "ocpp1.6")
	exchange(t, c, []any{2, "boot", "BootNotification", map[string]any{"chargePointVendor": "Synthetic", "chargePointModel": "Fixture"}})
	l := newOwnerLab(t, cfg, &monitorMQTT{})
	l.set(false, "")
	l.h.reconcileAndPoll(context.Background())
	if len(l.list(context.Background(), t).List) != 1 {
		t.Fatal("cache not ready")
	}
	l.h.readyUntil = time.Now().Add(-time.Second)
	if len(l.list(context.Background(), t).List) != 0 {
		t.Fatal("expired cache exposed")
	}
	l.reject(401)
	l.h.reconcileAndPoll(context.Background())
	if !l.h.denied || l.h.current.access != "" {
		t.Fatal("runtime rejection not fail closed")
	}
}

func TestOwnerFreshBeforeAndAfterBridge(t *testing.T) {
	b, _, cfg := testBridge(t)
	var lab *ownerLab
	calls := 0
	mode := ""
	wrapped := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == snapshotPath {
			calls++
			switch mode {
			case "revoke":
				lab.set(false, "")
			case "error":
				lab.reject(503)
			case "callback":
				lab.h.OnEvent(context.Background(), sdk.EventNotification{})
			}
		}
		b.ServeHTTP(w, r)
	}))
	defer wrapped.Close()
	cfg["bridge_url"] = wrapped.URL
	c := dialTest(t, wrapped, "CP16", "ocpp1.6")
	exchange(t, c, []any{2, "boot", "BootNotification", map[string]any{"chargePointVendor": "Synthetic", "chargePointModel": "Fixture"}})
	rec := &monitorMQTT{}
	lab = newOwnerLab(t, cfg, rec)
	lab.mu.Lock()
	lab.rows = nil
	lab.mu.Unlock()
	lab.h.reconcileAndPoll(context.Background())
	if calls != 0 {
		t.Fatal("bridge dial before authorized owner access")
	}
	for _, m := range []string{"revoke", "error", "callback"} {
		mode = m
		lab.reject(200)
		lab.set(true, "fixture-only")
		before := calls
		lab.h.reconcileAndPoll(context.Background())
		if calls != before+1 || len(rec.sent) != 0 || lab.h.current.access != "" {
			t.Fatalf("obsolete access survived %s", m)
		}
	}
}
func TestOwnerFreshBeforeEachPublish(t *testing.T) {
	_, srv, cfg := testBridge(t)
	c := dialTest(t, srv, "CP16", "ocpp1.6")
	exchange(t, c, []any{2, "boot", "BootNotification", map[string]any{"chargePointVendor": "Synthetic", "chargePointModel": "Fixture"}})
	exchange(t, c, []any{2, "meter", "MeterValues", map[string]any{"connectorId": 0, "meterValue": []any{map[string]any{"timestamp": "2026-12-26T01:01:00Z", "sampledValue": []any{map[string]any{"value": "7", "unit": "W", "measurand": "Power.Active.Import"}}}}}})
	for _, mode := range []string{"revoke", "503", "rotate"} {
		t.Run(mode, func(t *testing.T) {
			rec := &monitorMQTT{}
			l := newOwnerLab(t, cfg, rec)
			rec.onTelemetryWait = func() {
				switch mode {
				case "revoke":
					l.set(false, "")
				case "503":
					l.reject(503)
				case "rotate":
					l.set(true, "rotated")
				}
			}
			l.h.reconcileAndPoll(context.Background())
			if len(rec.sent) != 1 || rec.sent[0].topic != "devices/telemetry" || l.h.current.access != "" || len(l.h.observations) != 0 {
				t.Fatal("stale scope authorized status or watermark")
			}
		})
	}
}
