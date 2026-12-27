package main

import (
	"context"
	"strings"
	"testing"
)

func TestTransactionEventMonitoringReadOnly(t *testing.T) {
	_, srv, cfg := testBridge(t)
	for _, tc := range []struct{ id, proto string }{{"CP201", "ocpp2.0.1"}, {"CP21", "ocpp2.1"}} {
		c := dialTest(t, srv, tc.id, tc.proto)
		boot := map[string]any{"chargingStation": map[string]any{"vendorName": "Test", "model": "Test"}, "reason": "PowerUp"}
		if r := exchange(t, c, []any{2, "B", "BootNotification", boot}); r[0] != float64(3) {
			t.Fatal(r)
		}
		event := func(id string, seq int, typ, ts string) map[string]any {
			return map[string]any{"eventType": typ, "timestamp": ts, "triggerReason": "MeterValuePeriodic", "seqNo": seq, "transactionInfo": map[string]any{"transactionId": id, "chargingState": "Charging"}, "evse": map[string]any{"id": 1, "connectorId": 1}, "meterValue": []any{map[string]any{"timestamp": ts, "sampledValue": []any{map[string]any{"value": 12.0, "unitOfMeasure": map[string]any{"unit": "kWh"}}}}}}
		}
		r := exchange(t, c, []any{2, "T1", "TransactionEvent", event("tx-1", 3, "Updated", "2026-12-01T00:03:00Z")})
		if r[0] != float64(3) || len(r[2].(map[string]any)) != 0 {
			t.Fatal(r)
		}
		late := event("tx-1", 2, "Started", "2026-12-01T00:02:00Z")
		r = exchange(t, c, []any{2, "T2", "TransactionEvent", late})
		if r[0] != float64(3) {
			t.Fatal(r)
		}
		out, e := Collect(context.Background(), cfg)
		if e != nil {
			t.Fatal(e)
		}
		m := out[tc.id]
		if m["transaction/sequence"] != float64(3) || m["transaction/event_type"] != "Updated" || m["transaction/evse/1/meter/Energy.Active.Import.Register/all/Outlet/Sample.Periodic/Wh/value"] != float64(12000) {
			t.Fatal(m)
		}
		for k := range m {
			if strings.Contains(k, "idToken") {
				t.Fatal("identity leaked")
			}
		}
		next := event("tx-2", 0, "Started", "2026-12-01T01:00:00Z")
		delete(next, "evse")
		delete(next, "meterValue")
		if r = exchange(t, c, []any{2, "T3", "TransactionEvent", next}); r[0] != float64(3) {
			t.Fatal(r)
		}
		out, e = Collect(context.Background(), cfg)
		if e != nil {
			t.Fatal(e)
		}
		m = out[tc.id]
		if m["transaction/id"] != "tx-2" || m["transaction/evse_id"] != nil {
			t.Fatal(m)
		}
	}
}
