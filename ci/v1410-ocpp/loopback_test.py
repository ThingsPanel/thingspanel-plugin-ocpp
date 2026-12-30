"""Actual production bridge/replay source check: synthetic localhost only.
Pass an exact candidate binary built on this workstation; no ThingsPanel API.
"""
import subprocess,sys,socket,tempfile,pathlib,os,time,json,urllib.request
from fixture import materialize,first,fresh,STATION,POWER,ENERGY,same_timestamp
def run_check(binary):
 with tempfile.TemporaryDirectory() as td:
  p=pathlib.Path(td)/'fixture';materialize(p)
  bearer=(p/'bridge.env').read_text().split('=',1)[1].strip();pw=(p/'station.env').read_text().split('=',1)[1].strip()
  with socket.socket() as s:s.bind(('127.0.0.1',0));port=s.getsockname()[1]
  base=f'http://127.0.0.1:{port}'
  env=os.environ.copy();env['OCPP_SNAPSHOT_TOKEN']=bearer
  bridge=subprocess.Popen([binary,'bridge','-listen',f'127.0.0.1:{port}','-stations',str(p/'stations.json'),'-heartbeat','30'],env=env,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
  op=urllib.request.build_opener(urllib.request.ProxyHandler({}))
  def snap(connected,w,ts):
   req=urllib.request.Request(base+'/api/v1/ocpp/snapshot',headers={'Authorization':'Bearer '+bearer})
   try:
    with op.open(req,timeout=1) as r:o=json.load(r)
   except OSError:return False
   if len(o['stations'])!=1:return False
   x=o['stations'][0];d=x['telemetry'];return x['id']==STATION and x['protocol']=='ocpp1.6' and x['connected'] is connected and d.get(ENERGY)==1250 and d.get(POWER)==w and same_timestamp(d.get(POWER.replace('/value','/timestamp')),ts)
  def wait(fn):
   end=time.monotonic()+5
   while time.monotonic()<end:
    if fn():return
    time.sleep(.1)
   raise RuntimeError('loopback fixture timeout')
  active=[]
  def replay(f):
   e=os.environ.copy();e['OCPP_STATION_PASSWORD']=pw
   q=subprocess.Popen([binary,'replay','-url',f'ws://127.0.0.1:{port}/ocpp/{STATION}','-protocol','ocpp1.6','-file',str(p/f),'-hold','3s'],env=e,stdout=subprocess.PIPE,stderr=subprocess.DEVNULL,text=True)
   active.append(q);return q
  def complete(q):
   out,_=q.communicate(timeout=8);assert q.returncode==0
   rows=[json.loads(x) for x in out.splitlines()];assert [x[0] for x in rows]==[3,3,3,3] and rows[0][2]['status']=='Accepted';active.remove(q)
  try:
   time.sleep(.4);first(p);ts=(p/'first-ts').read_text()
   q=replay('first.jsonl');wait(lambda:snap(True,7200,ts));complete(q);assert bridge.poll() is None;wait(lambda:snap(False,7200,ts));print('PASS production bridge WS first sample, station exit and bridge alive/offline cache')
   q=replay('first.jsonl');wait(lambda:snap(True,7200,ts));complete(q);assert bridge.poll() is None;wait(lambda:snap(False,7200,ts));print('PASS production bridge equal source timestamp reconnect')
   fresh(p);ts=(p/'fresh-ts').read_text();q=replay('fresh.jsonl');wait(lambda:snap(True,5000,ts));complete(q);assert bridge.poll() is None;print('PASS production bridge genuinely newer source sample')
  finally:
   for q in active:
    if q.poll() is None:q.terminate()
    q.wait(timeout=5)
   bridge.terminate();bridge.wait(timeout=5)
if __name__=='__main__':run_check(str(pathlib.Path(sys.argv[1]).resolve()))
