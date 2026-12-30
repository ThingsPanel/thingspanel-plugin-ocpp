package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	mqtt "github.com/eclipse/paho.mqtt.golang"
	sdk "github.com/thingspanel/device-connector-sdk-go"
	"strings"
	"sync"
	"time"
)

type handler struct {
	info                             sdk.ConnectorInfo
	owner                            ownerConfig
	platform                         *sdk.PlatformClient
	mu                               sync.Mutex
	epoch                            uint64
	cancel                           context.CancelFunc
	current                          scope
	readyUntil                       time.Time
	denied                           bool
	lastBoundAccess                  string
	watermarkAccess, watermarkDevice string
	observations                     map[string]time.Time
	client                           mqtt.Client
	reconcile                        chan struct{}
	// Test-only injection; production uses the scoped device credentials.
	connectOverride func(scope) mqtt.Client
}

func newHandler(info sdk.ConnectorInfo, owner ownerConfig) *handler {
	return &handler{info: info, owner: owner, reconcile: make(chan struct{}, 1), observations: map[string]time.Time{}}
}
func (h *handler) FormConfigFor(ctx context.Context, req sdk.FormConfigRequest) (sdk.FormConfig, error) {
	if req.FormType == "CFG" {
		return sdk.FormConfig{Schema: map[string]any{"type": "object", "properties": map[string]any{"remote_id": map[string]any{"type": "string"}, "device_number": map[string]any{"type": "string"}}, "required": []string{"remote_id", "device_number"}}}, nil
	}
	return h.FormConfig(ctx)
}
func (h *handler) RawFormDataFor(_ context.Context, req sdk.FormConfigRequest) (any, bool, error) {
	if req.FormType == "VCRT" {
		return map[string]any{}, true, nil
	}
	return nil, false, nil
}
func (h *handler) FormConfig(context.Context) (sdk.FormConfig, error) {
	return sdk.FormConfig{Schema: map[string]any{"type": "object", "title": "OCPP 自有设备接入", "properties": map[string]any{"owner_reference": map[string]any{"type": "string", "title": "管理员提供的随机接入引用", "inputType": "password"}, "own_device_authorized": map[string]any{"type": "boolean", "title": "确认设备及私有 bridge 已授权", "default": false}}, "required": []string{"owner_reference", "own_device_authorized"}}, UISchema: map[string]any{"owner_reference": map[string]any{"ui:widget": "password"}}}, nil
}
func (h *handler) ListDevices(_ context.Context, req sdk.DeviceListRequest) (sdk.DeviceListResponse, error) {
	if !h.owner.accepts(object(json.RawMessage(req.Voucher))) {
		return sdk.DeviceListResponse{}, errors.New("invalid owner reference")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	// Generic opaque cache, no owner identity, bridge address, bearer or dial.
	if h.denied || h.current.access == "" || time.Now().After(h.readyUntil) {
		return sdk.DeviceListResponse{List: []sdk.DiscoveredDevice{}}, nil
	}
	list := []sdk.DiscoveredDevice{}
	if req.Page <= 1 {
		list = append(list, sdk.DiscoveredDevice{DeviceName: "OCPP authorized station", DeviceNumber: h.owner.external, Description: "Authorized private OCPP monitoring", ProtocolConfig: marshal(map[string]string{"remote_id": h.owner.remote, "device_number": h.owner.external})})
	}
	return sdk.DeviceListResponse{Total: 1, List: list}, nil
}
func (h *handler) hint() {
	h.invalidate()
	select {
	case h.reconcile <- struct{}{}:
	default:
	}
}
func (h *handler) OnDeviceAdd(context.Context, sdk.DeviceAddRequest) error { h.hint(); return nil }
func (h *handler) OnConfigUpdate(context.Context, sdk.ConfigUpdateRequest) error {
	h.hint()
	return nil
}
func (h *handler) OnDeviceDelete(context.Context, sdk.DeviceDeleteRequest) error {
	h.hint()
	return nil
}
func (h *handler) OnEvent(context.Context, sdk.EventNotification) error { h.hint(); return nil }
func (h *handler) clearLocked() {
	h.current = scope{}
	h.readyUntil = time.Time{}
	if h.client != nil {
		h.client.Disconnect(0)
		h.client = nil
	}
}
func (h *handler) clear(epoch uint64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.epoch == epoch {
		h.clearLocked()
	}
}
func (h *handler) invalidate() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.epoch++
	if h.cancel != nil {
		h.cancel()
	}
	h.clearLocked()
}
func (h *handler) currentLocked(ctx context.Context, epoch uint64, s scope, c mqtt.Client) bool {
	return ctx.Err() == nil && h.epoch == epoch && !h.denied && h.current == s && h.client == c
}
func (h *handler) connect(ctx context.Context, epoch uint64, s scope) mqtt.Client {
	h.mu.Lock()
	c := h.client
	h.mu.Unlock()
	if c != nil && c.IsConnected() {
		return c
	}
	if h.info.MQTTBroker == "" || !h.authorized(ctx, epoch, s) {
		return nil
	}
	if h.connectOverride != nil {
		c = h.connectOverride(s)
	} else {
		opts := mqtt.NewClientOptions().AddBroker(h.info.MQTTBroker).SetClientID("ocpp-" + s.id).SetUsername(s.token).SetPassword(s.password).SetConnectTimeout(5 * time.Second).SetAutoReconnect(false)
		c = mqtt.NewClient(opts)
		t := c.Connect()
		if !t.WaitTimeout(5*time.Second) || t.Error() != nil {
			c.Disconnect(0)
			return nil
		}
	}
	if c == nil {
		return nil
	}
	if !h.authorized(ctx, epoch, s) {
		c.Disconnect(0)
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if ctx.Err() != nil || h.epoch != epoch || h.denied || h.current != s {
		c.Disconnect(0)
		return nil
	}
	if h.client != nil && h.client != c {
		h.client.Disconnect(0)
	}
	h.client = c
	return c
}
func (h *handler) send(ctx context.Context, epoch uint64, s scope, c mqtt.Client, topic string, value []byte) bool {
	if !h.authorized(ctx, epoch, s) {
		return false
	}
	h.mu.Lock()
	if !h.currentLocked(ctx, epoch, s, c) {
		h.mu.Unlock()
		return false
	}
	h.mu.Unlock()
	t := c.Publish(topic, 0, false, value)
	return t.WaitTimeout(5*time.Second) && t.Error() == nil
}
func (h *handler) publishOwner(ctx context.Context, epoch uint64, s scope, data map[string]any) {
	connected, ok := data["connected"].(bool)
	if !ok {
		return
	}
	c := h.connect(ctx, epoch, s)
	if c == nil {
		return
	}
	if !connected {
		h.send(ctx, epoch, s, c, "devices/status/"+s.id, []byte("0"))
		return
	}
	h.mu.Lock()
	if !h.currentLocked(ctx, epoch, s, c) {
		h.mu.Unlock()
		return
	}
	events, advance := freshObservation(data, h.observations)
	h.mu.Unlock()
	if len(events) > 0 {
		if payload, e := json.Marshal(events); e == nil && h.send(ctx, epoch, s, c, "devices/telemetry", payload) && h.authorized(ctx, epoch, s) {
			h.mu.Lock()
			if h.currentLocked(ctx, epoch, s, c) {
				for k, v := range advance {
					if v.After(h.observations[k]) {
						h.observations[k] = v
					}
				}
			}
			h.mu.Unlock()
		}
	}
	// Status remains independent, but requires a fresh owner scope after any
	// slow telemetry publication. Broker authorization remains non-atomic.
	h.send(ctx, epoch, s, c, "devices/status/"+s.id, []byte("1"))
}
func value(m map[string]any, k string) string {
	if m == nil {
		return ""
	}
	s, _ := m[k].(string)
	return strings.TrimSpace(s)
}
func marshal(v any) string { b, _ := json.Marshal(v); return string(b) }
func clone(m map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range m {
		out[k] = v
	}
	return out
}
func deviceNumber(source, id string) string {
	digest := sha256.Sum256([]byte(marshal([]string{"ocpp", source, id})))
	return fmt.Sprintf("tp-%x", digest[:14])
}

type Device struct{ ID, Name, Description string }

func freshObservation(data map[string]any, last map[string]time.Time) (map[string]any, map[string]time.Time) {
	out := map[string]any{}
	advance := map[string]time.Time{}
	meterRoots := map[string]bool{}
	newKeys := 0
	for k, v := range data {
		meter := strings.Contains(k, "/meter/") && strings.HasSuffix(k, "/timestamp")
		status := strings.HasSuffix(k, "/status_timestamp")
		heartbeat := k == "heartbeat_at"
		if !meter && !status && !heartbeat {
			continue
		}
		stamp, ok := v.(string)
		if !ok {
			continue
		}
		observed, e := time.Parse(time.RFC3339Nano, stamp)
		if e != nil || !observed.After(last[k]) {
			continue
		}
		if _, known := last[k]; !known && len(last)+newKeys >= 4096 {
			continue
		}
		if meter {
			root := strings.TrimSuffix(k, "/timestamp")
			reading, ok := data[root+"/value"]
			unit, uok := data[root+"/unit"]
			if !ok || !uok {
				continue
			}
			out[root+"/value"] = reading
			out[root+"/unit"] = unit
			// Retain existing optional context only for an actual fresh
			// reading at the same endpoint, not a heartbeat/status-only event.
			meterRoots[strings.SplitN(root, "/meter/", 2)[0]] = true
		} else if status {
			root := strings.TrimSuffix(k, "/status_timestamp")
			state, ok := data[root+"/status"]
			if !ok {
				continue
			}
			out[root+"/status"] = state
			if v, ok := data[root+"/error_code"]; ok {
				out[root+"/error_code"] = v
			}
		}
		if _, known := last[k]; !known {
			newKeys++
		}
		out[k] = stamp
		advance[k] = observed
	}
	if len(advance) == 0 {
		return out, advance
	}
	for root := range meterRoots {
		if v, ok := data[root+"/transaction_id"]; ok {
			out[root+"/transaction_id"] = v
		}
	}
	for _, k := range []string{"vendor", "model", "firmware_version", "serial_number", "ocpp_version", "connected", "last_seen", "age_seconds"} {
		if v, ok := data[k]; ok {
			out[k] = v
		}
	}
	return out, advance
}
