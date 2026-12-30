#!/usr/bin/env bash
set -Eeuo pipefail
umask 077
CI="$(cd "$(dirname "$0")" && pwd -P)"
# HOLD default. No Docker/API or credentials before explicit reviewed pin/runner validation.
python3 "$CI/preflight.py" "${TP819_PINS:-$CI/pins.HOLD.json}" "${TP819_SOURCE:-}" "${TP819_CONTRACT_REVIEW:-}"
REPO="$(cd "$TP819_SOURCE" && pwd -P)"; BASE="$(dirname "$TP819_LAB_DIR")"
test ! -e "$BASE";mkdir -m 700 -p "$TP819_LAB_DIR" "$TP819_EVIDENCE" "$BASE/private"
E="$TP819_EVIDENCE/acceptance.txt"; : > "$E"; STAGE=initialization
note(){ printf '%s\n' "$*" | tee -a "$E"; }
step(){ STAGE="$1"; shift; note "START $STAGE"; "$@" > "$BASE/private/$STAGE.log" 2>&1; note "PASS $STAGE"; }
finish(){
 rc=$?;set +e
 ((rc==0)) || note "FAIL $STAGE exit=$rc; private logs withheld"
 for f in actual-install actual-negative actual-bind actual-first-read actual-offline actual-replay actual-fresh actual-cleanup; do
  [[ ! -f "$BASE/private/$f.log" ]] || grep -E '^PASS GATE (enabled exact image and scoped secret config|wrong optout and copied foreign binding no bridge or data|official discovery and owner bind|actual current history online and connected cached meter stable|station offline bridge alive no new old meter|reconnect equal source timestamp no new meter|genuinely newer source sample actual current history|owner revoke quiet candidate peer and normal disable)$' "$BASE/private/$f.log" >> "$E" || true
 done
 if [[ -f "$BASE/private/native-package-load.log" ]];then grep -E '^(PASS native artifact 18210657230 exact AMD64 OCI/config/archive/tag; no candidate rebuild|FAIL NATIVE PACKAGE load)$' "$BASE/private/native-package-load.log" >> "$E" || true;fi
 if [[ -f "$BASE/private/native-package-installed.log" ]];then grep -E '^(PASS GATE native installed rootless package source=63 toolchain=11 total=74 app_sha256=[0-9a-f]{64} config=sha256:[0-9a-f]{64}|FAIL NATIVE PACKAGE installed)$' "$BASE/private/native-package-installed.log" >> "$E" || true;fi
 if [[ -f "$BASE/private/exact-peer-network.log" ]];then grep -E '^FAIL PEER GATE (network-inspect|network-topology|bridge-filter-read|bridge-filter-modprobe|bridge-filter-enable|bridge-filter-readback|candidate-inspect|candidate-network|candidate-image|candidate-rootless|compose-backend|backend-network|backend-alias|compose-broker-owner|broker-owner-network|broker-owner-alias|compose-mosquitto|mosquitto-namespace|fixture-inspect|fixture-network|fixture-ip|peer-uniqueness|iptables-chain-create|iptables-rule-add|iptables-jump|iptables-readback|peer-journal|preflight-input|unexpected)$' "$BASE/private/exact-peer-network.log" >> "$E" || true;fi
 if [[ -f "$TP819_LAB_DIR/ocpp-private.json" ]];then
 python3 - "$TP819_LAB_DIR/ocpp-private.json" <<'PY' >/dev/null 2>&1
import json,sys,os,re,subprocess
s=json.load(open(sys.argv[1]));cid=s.get('cid','');p=os.environ['TP819_PROJECT'];assert re.fullmatch('[0-9a-f]{64}',cid)
x=json.loads(subprocess.check_output(['docker','inspect',cid]))[0];assert x['Image']==subprocess.check_output(['docker','image','inspect',p+'-ocpp:local','--format','{{.Id}}'],text=True).strip() and p+'_thingspanel_network' in x['NetworkSettings']['Networks']
subprocess.run(['docker','rm','-f',cid],check=True)
PY
 fi
 docker rm -f "$TP819_PROJECT-replay" "$TP819_PROJECT-simulator" "tp-agent-$TP819_PROJECT" >/dev/null 2>&1 || true
 if [[ -f "$TP819_LAB_DIR/docker-compose.yml" && -f "$TP819_LAB_DIR/.env" ]];then (cd "$TP819_LAB_DIR";docker compose down --volumes --remove-orphans) >/dev/null 2>&1 || true;fi
 # Never remove protections if any project container remains or readback fails.
 if running=$(docker ps -q --filter "network=${TP819_PROJECT}_thingspanel_network" 2>/dev/null) && [[ -z "$running" ]];then
  if [[ -f "$BASE/private/peer-fence.json" ]];then
   python3 - "$BASE/private/peer-fence.json" <<'PY' >/dev/null 2>&1
import json,sys,subprocess
p=json.load(open(sys.argv[1]));base=['iptables','--wait','10'];j=['DOCKER-USER','-s',p['source'],'-m','comment','--comment',p['tag'],'-j',p['chain']]
if subprocess.run(base+['-C']+j).returncode==0:subprocess.run(base+['-D']+j,check=True)
subprocess.run(base+['-F',p['chain']],check=True);subprocess.run(base+['-X',p['chain']],check=True)
PY
  fi
  if [[ -f "$BASE/private/egress-deny-installed" ]];then iptables -D DOCKER-USER -s 172.31.219.0/24 ! -d 172.31.219.0/24 -m comment --comment "$TP819_PROJECT-ocpp-only" -j REJECT >/dev/null 2>&1 || true;fi
 fi
 rm -rf -- "$BASE/private" "$TP819_LAB_DIR";rm -f -- "$RUNNER_TEMP/$TP819_PROJECT-native.zip";exit "$rc"
}
trap finish EXIT
cp "$TP819_PINS" "$BASE/private/pins.json"
note 'OCPP owner-scoped synthetic monitoring test only; no real devices or release'
note "exact OCPP candidate $(git -C "$REPO" rev-parse HEAD)"
step native-package-load python3 "$CI/native_package.py" load
source "$CI/official_stock_prefix.sh"
STAGE=fixture-material
step ensure-official-lab-alpine docker pull --platform linux/amd64 alpine@sha256:bc21487101ae47172509130ee1092cc273a831968d64b617776d1f69c81e42ab
IMAGE=$(docker image inspect "$TP819_PROJECT-ocpp:local" --format '{{.Id}}');[[ "$IMAGE" == sha256:3ded86a0e592d5d898f176ca7edbaf976c9c78186a18a3c687c8732918b200a2 ]]
# Only local synthetic generated credentials; no fixture CA, no public endpoints.
step fixture-init python3 "$CI/fixture.py" init "$BASE/private/fixture"
step bridge docker run -d --name "$TP819_PROJECT-simulator" --network "${TP819_PROJECT}_thingspanel_network" --ip 172.31.219.240 --user 65534:65534 --read-only --cap-drop ALL --security-opt no-new-privileges --env-file "$BASE/private/fixture/bridge.env" --mount "type=bind,source=$BASE/private/fixture/stations.json,target=/fixture/stations.json,readonly" "$TP819_PROJECT-ocpp:local" bridge -listen 0.0.0.0:9220 -stations /fixture/stations.json -heartbeat 240
STAGE=isolated-network
python3 - <<'PY'
import json,os,subprocess
p=os.environ['TP819_PROJECT'];n=json.loads(subprocess.check_output(['docker','network','inspect',p+'_thingspanel_network']))[0];assert n['IPAM']['Config'][0]['Subnet']=='172.31.219.0/24' and not n.get('EnableIPv6')
s=json.loads(subprocess.check_output(['docker','inspect',p+'-simulator']))[0];assert s['NetworkSettings']['Networks'][n['Name']]['IPAddress']=='172.31.219.240' and not s['HostConfig'].get('PortBindings')
PY
iptables -I DOCKER-USER -s 172.31.219.0/24 ! -d 172.31.219.0/24 -m comment --comment "$TP819_PROJECT-ocpp-only" -j REJECT
touch "$BASE/private/egress-deny-installed";iptables -C DOCKER-USER -s 172.31.219.0/24 ! -d 172.31.219.0/24 -m comment --comment "$TP819_PROJECT-ocpp-only" -j REJECT
step lab-signing-key openssl genpkey -algorithm EC -pkeyopt ec_paramgen_curve:P-256 -out "$BASE/private/trust/lab-only-key.pem"
step lab-public-root openssl pkey -in "$BASE/private/trust/lab-only-key.pem" -pubout -out "$BASE/private/trust/lab-only-root.pem"
python3 - "$REPO/plugin-catalog-entry.example.json" "$BASE/private/catalog-entry.json" "$IMAGE" <<'PY'
import json,sys
p=json.load(open(sys.argv[1]));p.pop('delivery',None);p['image_id']=sys.argv[3];p['image_platform']='linux/amd64';p['version']='2.0.0-lab.5df27f3';json.dump(p,open(sys.argv[2],'w'))
PY
step lab-sign-catalog python3 tools/plugin_catalog.py publish --key "$BASE/private/trust/lab-only-key.pem" --out "$BASE/private/catalog" --version "$TP819_PROJECT" --plugin-file "$BASE/private/catalog-entry.json"
step lab-verify-catalog python3 tools/plugin_catalog.py verify --trust-root "$BASE/private/trust/lab-only-root.pem" --catalog "$BASE/private/catalog/plugin-catalog.json"
step start-official-agent python3 tools/agent_host.py up --stack-dir "$PWD" --agent-dir "$PWD/.tp-agent" --agent-bin "$BASE/private/tp-agent-linux-amd64" --catalog "$BASE/private/catalog/plugin-catalog.json" --trust-root "$BASE/private/trust/lab-only-root.pem" --agent-image 'registry.cn-hangzhou.aliyuncs.com/thingspanel/thingspanel-go@sha256:eb1409e8804845420f634a74c314ffc6debd580e52c19d4e6ce8cb8d8e7b0281' --network "${TP819_PROJECT}_thingspanel_network" --defer-scope-watcher
step actual-install python3 "$CI/owner_probe.py" install
step native-package-installed python3 "$CI/native_package.py" installed
step exact-peer-network python3 "$CI/apply_candidate_peer_fence.py"
step actual-negative python3 "$CI/owner_probe.py" negative
replay(){ docker run -d --name "$TP819_PROJECT-replay" --network "${TP819_PROJECT}_thingspanel_network" --user 65534:65534 --read-only --cap-drop ALL --security-opt no-new-privileges --env-file "$BASE/private/fixture/station.env" --mount "type=bind,source=$BASE/private/fixture/$1.jsonl,target=/fixture/frames.jsonl,readonly" "$TP819_PROJECT-ocpp:local" replay -url ws://172.31.219.240:9220/ocpp/LAB-CP16 -protocol ocpp1.6 -file /fixture/frames.jsonl -hold 600s; }
stop_replay(){ docker stop --time 10 "$TP819_PROJECT-replay";docker rm "$TP819_PROJECT-replay"; }
step first-frames python3 "$CI/fixture.py" first "$BASE/private/fixture"
step first-replay replay first
step actual-bind python3 "$CI/owner_probe.py" initial
step refresh-broker-scope python3 tools/scope_sync.py once --stack-dir "$PWD"
step actual-first-read python3 "$CI/owner_probe.py" first-read
step disconnect-station stop_replay
step actual-offline python3 "$CI/owner_probe.py" offline
step equal-replay replay first
step actual-replay python3 "$CI/owner_probe.py" replay
step stop-equal-replay stop_replay
step fresh-frames python3 "$CI/fixture.py" fresh "$BASE/private/fixture"
step fresh-replay replay fresh
step actual-fresh python3 "$CI/owner_probe.py" fresh
step actual-cleanup python3 "$CI/owner_probe.py" cleanup
note 'PASS fixed synthetic stock OCPP1.6 owner monitoring gates, no hardware/publication'
