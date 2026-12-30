"""Generate only synthetic OCPP1.6 frames and two independent fixture credentials."""
import datetime,json,pathlib,secrets,sys
STATION='LAB-CP16'
ENERGY='connector/1/meter/Energy.Active.Import.Register/all/Outlet/Sample.Periodic/Wh/value'
POWER='connector/1/meter/Power.Active.Import/all/Outlet/Sample.Periodic/W/value'
def peer_count_from_save(text,chain,ip):
 import re,shlex
 exact=['-A',chain,'-d',ip+'/32','-p','tcp','-m','tcp','--dport','9220','-j','ACCEPT']
 hits=[]
 for line in text.splitlines():
  m=re.fullmatch(r'\[([0-9]+):([0-9]+)\] (.+)',line)
  if m and shlex.split(m.group(3))==exact:hits.append(int(m.group(1)))
 if len(hits)!=1:raise ValueError('exact candidate bridge packet counter unavailable')
 return hits[0]
def same_timestamp(a,b):
 try:return datetime.datetime.fromisoformat(a.replace('Z','+00:00'))==datetime.datetime.fromisoformat(b.replace('Z','+00:00'))
 except (TypeError,AttributeError,ValueError):return False
def timestamp():return datetime.datetime.now(datetime.timezone.utc).isoformat(timespec='milliseconds').replace('+00:00','Z')
def frames(ts,watts):
 if watts not in (7200,5000):raise ValueError('only fixed synthetic samples')
 return [[2,'boot','BootNotification',{'chargePointVendor':'SyntheticFixture','chargePointModel':'Generic1.6J'}],
 [2,'hb','Heartbeat',{}],[2,'status','StatusNotification',{'connectorId':1,'errorCode':'NoError','status':'Charging','timestamp':ts}],
 [2,'meter','MeterValues',{'connectorId':1,'meterValue':[{'timestamp':ts,'sampledValue':[{'value':'1.25','unit':'kWh'},{'value':str(watts),'measurand':'Power.Active.Import','unit':'W'}]}]}]]
def write_frames(p,ts,w):
 p.write_text(''.join(json.dumps(f,separators=(',',':'))+'\n' for f in frames(ts,w)));p.chmod(0o444)
def materialize(path):
 path=pathlib.Path(path);path.mkdir(mode=0o700)
 bearer=secrets.token_hex(32);password=secrets.token_hex(32);assert bearer!=password
 (path/'stations.json').write_text(json.dumps({STATION:{'password':password,'protocols':['ocpp1.6']}}));(path/'stations.json').chmod(0o444)
 (path/'bridge.env').write_text('OCPP_SNAPSHOT_TOKEN='+bearer+'\n')
 (path/'station.env').write_text('OCPP_STATION_PASSWORD='+password+'\n')
 for f in ('bridge.env','station.env'):(path/f).chmod(0o600)
def first(path):
 p=pathlib.Path(path);ts=timestamp();write_frames(p/'first.jsonl',ts,7200);(p/'first-ts').write_text(ts)
def fresh(path):
 p=pathlib.Path(path);ts=timestamp();assert ts>(p/'first-ts').read_text();write_frames(p/'fresh.jsonl',ts,5000);(p/'fresh-ts').write_text(ts)
if __name__=='__main__':
 from preflight import runtime_guard
 runtime_guard()
 {'init':materialize,'first':first,'fresh':fresh}[sys.argv[1]](sys.argv[2])
