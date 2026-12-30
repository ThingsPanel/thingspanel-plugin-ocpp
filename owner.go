package main

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

var idPattern = regexp.MustCompile("^[A-Za-z0-9_-]{1,128}$")
var refPattern = regexp.MustCompile("^[0-9a-f]{64}$")

type ownerConfig struct {
	tenant, ref, source, station, protocol, remote, external string
	target                                                   map[string]any
}

func loadOwner(get func(string) string) (ownerConfig, error) {
	return parseOwner(get("OCPP_OWNER_TENANT_ID"), get("OCPP_OWNER_REFERENCE_SECRET"), get("OCPP_OWNER_SOURCE_ID"), get("OCPP_OWNER_STATION_ID"), get("OCPP_OWNER_PROTOCOL"), get("OCPP_OWNER_BRIDGE_ORIGIN"), get("OCPP_OWNER_BRIDGE_TOKEN"), false)
}
func parseOwner(tenant, ref, source, station, protocol, origin, token string, fixtureOnly bool) (ownerConfig, error) {
	fail := errors.New("invalid OCPP explicit owner setup")
	if !idPattern.MatchString(tenant) || !refPattern.MatchString(ref) || strings.Trim(ref, "0") == "" || !idPattern.MatchString(source) || !stationIDPattern.MatchString(station) || versionDirectory(protocol) == "" || len(token) < 16 || len(token) > 1024 || strings.TrimSpace(token) != token || strings.ContainsAny(token, "\r\n\x00") {
		return ownerConfig{}, fail
	}
	u, e := url.Parse(origin)
	if e != nil || u == nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/") || u.RawPath != "" {
		return ownerConfig{}, fail
	}
	ip, e := netip.ParseAddr(u.Hostname())
	port, pe := strconv.Atoi(u.Port())
	if e != nil || ip.Is4In6() || ip.Zone() != "" || (!ip.IsPrivate() && !(fixtureOnly && ip.IsLoopback())) || pe != nil || port < 1 || port > 65535 || strconv.Itoa(port) != u.Port() {
		return ownerConfig{}, fail
	}
	external := deviceNumber(source, station)
	return ownerConfig{tenant: tenant, ref: ref, source: source, station: station, protocol: protocol, remote: external, external: external, target: map[string]any{"bridge_url": strings.TrimRight(u.String(), "/"), "api_token": token}}, nil
}

// Require unambiguous authenticated scope JSON before decoding typed rows.
func uniqueJSON(raw []byte) bool {
	d := json.NewDecoder(bytes.NewReader(raw))
	var scan func(int) bool
	scan = func(depth int) bool {
		if depth > 64 {
			return false
		}
		t, e := d.Token()
		if e != nil {
			return false
		}
		switch t {
		case json.Delim('{'):
			seen := map[string]bool{}
			for d.More() {
				v, e := d.Token()
				k, ok := v.(string)
				if e != nil || !ok || seen[k] {
					return false
				}
				seen[k] = true
				if !scan(depth + 1) {
					return false
				}
			}
			end, e := d.Token()
			return e == nil && end == json.Delim('}')
		case json.Delim('['):
			for d.More() {
				if !scan(depth + 1) {
					return false
				}
			}
			end, e := d.Token()
			return e == nil && end == json.Delim(']')
		}
		return true
	}
	return scan(0) && d.Decode(new(any)) == io.EOF
}

// Strict small object decoder prevents duplicated voucher keys being interpreted
// differently by callbacks and authoritative owner scope.
func object(raw json.RawMessage) map[string]any {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		raw = []byte(s)
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	tok, e := d.Token()
	if e != nil || tok != json.Delim('{') {
		return nil
	}
	out := map[string]any{}
	for d.More() {
		k, e := d.Token()
		key, ok := k.(string)
		if e != nil || !ok {
			return nil
		}
		if _, exists := out[key]; exists {
			return nil
		}
		var value any
		if d.Decode(&value) != nil {
			return nil
		}
		out[key] = value
	}
	tok, e = d.Token()
	if e != nil || tok != json.Delim('}') || d.Decode(new(any)) != io.EOF {
		return nil
	}
	return out
}
func (o ownerConfig) accepts(v map[string]any) bool {
	ref, ok := v["owner_reference"].(string)
	authorized, _ := v["own_device_authorized"].(bool)
	return o.target != nil && len(v) == 2 && ok && len(ref) == 64 && authorized && subtle.ConstantTimeCompare([]byte(ref), []byte(o.ref)) == 1
}
