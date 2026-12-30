"""Disposable stock owner API gates; exact OCPP1.6 synthetic fixture only."""
import hashlib,json,math,os,pathlib,re,shlex,subprocess,sys,time
from preflight import runtime_guard,checked,META
from fixture import ENERGY,POWER,STATION,peer_count_from_save,same_timestamp
runtime_guard();ROOT=pathlib.Path(os.environ['TP819_LAB_DIR']);PR=ROOT.parent/'private'
P=checked(json.loads((PR/'pins.json').read_text()))
from lab_api import api,init,credentials,login,save_private,read_private,secrets
PROJECT=os.environ['TP819_PROJECT'];STATE='ocpp-private.json';FIX=PR/'fixture'
def gate(s):print('PASS GATE '+s,flush=True)
def run(*args):return subprocess.check_output(args,text=True,stderr=subprocess.DEVNULL,timeout=40)
def wait(fn,seconds=180):
 end=time.monotonic()+seconds
 while time.monotonic()<end:
  try:
   v=fn()
   if v:return v
  except (RuntimeError,TimeoutError,subprocess.SubprocessError):pass
  time.sleep(3)
 raise RuntimeError('bounded stock gate timeout')
def peer_count():
 p=json.loads((PR/'peer-fence.json').read_text())
 return peer_count_from_save(run('iptables-save','-c'),p['chain'],P['fixture_ip'])
def quiet(before,secs=25):time.sleep(secs);assert peer_count()==before
def snapshot(connected,watts,ts):
 # Same bridge private network namespace; no host published port/no candidate packet count.
 raw=run('docker','run','--rm','--network','container:'+PROJECT+'-simulator','--read-only','--cap-drop','ALL','--security-opt','no-new-privileges','--env-file',str(FIX/'bridge.env'),'alpine@sha256:bc21487101ae47172509130ee1092cc273a831968d64b617776d1f69c81e42ab','sh','-c','wget -qO- --header "Authorization: Bearer $OCPP_SNAPSHOT_TOKEN" http://127.0.0.1:9220/api/v1/ocpp/snapshot')
 o=json.loads(raw);rows=o['stations']
 if len(rows)!=1:return False
 x=rows[0];d=x['telemetry']
 assert x['id']==STATION and x['protocol']=='ocpp1.6'
 if x['connected'] is not connected:return False
 return d.get(ENERGY)==1250 and d.get(POWER)==watts and same_timestamp(d.get(POWER.replace('/value','/timestamp')),ts)
def tenant_id(admin,email):
 hits=[x for x in api('GET','/api/v1/user',admin,query={'email':email,'page':1,'page_size':10})['list'] if x.get('email')==email]
 assert len(hits)==1 and hits[0]['authority']=='TENANT_ADMIN';v=hits[0]['tenant_id'];assert re.fullmatch('[0-9a-f]{8}',v);return v
def cfg(st):
 return {'OCPP_OWNER_TENANT_ID':st['owner'],'OCPP_OWNER_REFERENCE_SECRET':st['ref'],'OCPP_OWNER_SOURCE_ID':'lab-ocpp','OCPP_OWNER_STATION_ID':STATION,'OCPP_OWNER_PROTOCOL':'ocpp1.6','OCPP_OWNER_BRIDGE_ORIGIN':'http://172.31.219.240:9220','OCPP_OWNER_BRIDGE_TOKEN':(FIX/'bridge.env').read_text().split('=',1)[1].strip()}
def redact(obj,st):
 text=json.dumps(obj,ensure_ascii=False)
 for k,v in cfg(st).items():
  if META[k]:assert v not in text
 assert (FIX/'station.env').read_text().split('=',1)[1].strip() not in text
def config(t,name):
 v=api('POST','/api/v1/device/template',t,{'name':name,'description':'Synthetic OCPP monitoring'})
 if isinstance(v,dict) and v.get('id'):tid=v['id']
 else:
  hits=[x for x in api('GET','/api/v1/device/template',t,query={'name':name,'page':1,'page_size':10})['list'] if x['name']==name];assert len(hits)==1;tid=hits[0]['id']
 for k,u in [(ENERGY,'Wh'),(POWER,'W')]:api('POST','/api/v1/device/model/telemetry',t,{'device_template_id':tid,'data_identifier':k,'data_name':k,'data_type':'Number','unit':u,'read_write_flag':'R','description':''})
 v=api('POST','/api/v1/device_config',t,{'name':name+' config','device_type':'1','protocol_type':'MQTT','device_conn_type':'B','device_template_id':tid});return v['id']
def access(t,pid,name,ref,authorized=True):
 voucher={'owner_reference':ref,'own_device_authorized':authorized};enc=json.dumps(voucher,separators=(',',':'))
 x=api('POST','/api/v1/service/access',t,{'name':name,'service_plugin_id':pid,'voucher':enc});assert x['id']
 rows=api('GET','/api/v1/service/access/list',t,query={'service_plugin_id':pid,'page':1,'page_size':100})['list']
 hits=[r for r in rows if r['id']==x['id']];assert len(hits)==1 and json.loads(hits[0]['voucher'])==voucher;return x['id'],enc
def discover(t,v):
 try:return api('GET','/api/v1/service/access/device/list',t,query={'voucher':v,'page':1,'page_size':10}).get('list',[])
 except RuntimeError:return []
EXT='tp-'+hashlib.sha256(json.dumps(['ocpp','lab-ocpp',STATION],separators=(',',':')).encode()).hexdigest()[:28]
PROTO={'remote_id':EXT,'device_number':EXT}
def bind(t,aid,did):
 out=api('POST','/api/v1/device/service/access/batch',t,{'service_access_id':aid,'device_list':[{'device_name':'OCPP synthetic','device_number':EXT,'device_config_id':did,'protocol_config':json.dumps(PROTO)}]})
 assert isinstance(out,list) and len(out)==1;return out[0]
def current(t,d,w):
 rows=api('GET','/api/v1/telemetry/datas/current/'+d,t);v={x.get('key'):x.get('value') for x in rows if x.get('device_id')==d and x.get('ts') is not None}
 return type(v.get(ENERGY)) in (float,int) and v[ENERGY]==1250 and type(v.get(POWER)) in (float,int) and v[POWER]==w
def history(t,d):
 end=int(time.time());return {k:api('GET','/api/v1/telemetry/datas/history',t,query={'device_id':d,'key':k,'start_time':end-900,'end_time':end+2}) for k in (ENERGY,POWER)}
def values(rows,w):
 return all(any(r.get('value')==v for r in rows[k]) for k,v in ((ENERGY,1250),(POWER,w)))
def canonical(rows):
 return {k:sorted(json.dumps(x,sort_keys=True,separators=(',',':')) for x in v) for k,v in rows.items()}
def online(t,d,w):
 v=api('GET','/api/v1/device/online/status/'+d,t);return v['is_online']==w and v['device_status']==w
def foreign_no_data(t,d):
 try:r=api('GET','/api/v1/telemetry/datas/current/'+d,t)
 except RuntimeError:r=[]
 assert not any(x.get('value') is not None and x.get('ts') is not None for x in r or [])
 for k in (ENERGY,POWER):
  end=int(time.time())
  try:r=api('GET','/api/v1/telemetry/datas/history',t,query={'device_id':d,'key':k,'start_time':end-900,'end_time':end+2})
  except RuntimeError:r=[]
  assert not any(x.get('value') is not None for x in r or [])
admin,tenant=init()
phase=sys.argv[1]
if phase=='install':
 st={'owner':tenant_id(admin,credentials()['tenant']['email']),'ref':secrets.token_hex(32),'wrong':secrets.token_hex(32)};save_private(STATE,st)
 req=cfg(st);entry=[x for x in api('GET','/api/v1/plugin/catalog',admin) if x['id']=='ocpp'];assert len(entry)==1 and not entry[0].get('installation')
 assert set(entry[0]['fields'])==set(META) and entry[0]['version']=='2.0.0-lab.5df27f3'
 for k,v in META.items():assert entry[0]['fields'][k]['secret'] is v
 partial=dict(req);partial.pop('OCPP_OWNER_BRIDGE_TOKEN')
 row=api('POST','/api/v1/plugin/installs',admin,{'plugin_id':'ocpp','config':partial},headers={'Idempotency-Key':'tp819-ocpp-stock'})
 st['iid']=row['id'];redact(row,st);assert row['state']=='pending_config'
 row=api('PUT','/api/v1/plugin/installs/'+st['iid']+'/config',admin,{'config':{'OCPP_OWNER_BRIDGE_TOKEN':req['OCPP_OWNER_BRIDGE_TOKEN']}});redact(row,st)
 def ready():
  r=api('GET','/api/v1/plugin/installs/'+st['iid'],admin);redact(r,st);return r if r['state']=='enabled' and r['health']=='ok' else None
 row=wait(ready,300);assert set(row['secrets_set'])=={k for k,v in META.items() if v} and row['config']=={k:v for k,v in req.items() if not META[k]}
 led=json.loads(run('docker','exec','tp-agent-'+PROJECT,'cat','/run/agent/state/state.json.activation'));cid=led['instances']['ocpp']['container_id'];assert re.fullmatch('[0-9a-f]{64}',cid)
 x=json.loads(run('docker','inspect',cid))[0];assert x['State']['Running'] and x['Config']['User']=='65534:65534' and x['HostConfig']['ReadonlyRootfs'] and 'ALL' in x['HostConfig']['CapDrop'] and not x['Mounts']
 assert x['Image']==run('docker','image','inspect',PROJECT+'-ocpp:local','--format','{{.Id}}').strip()
 env=dict(v.split('=',1) for v in x['Config']['Env'] if '=' in v);assert all(env.get(k)==v for k,v in req.items())
 st['cid']=cid;save_private(STATE,st);gate('enabled exact image and scoped secret config')
elif phase=='negative':
 st=read_private(STATE)
 # Peer firewall now active: no legitimate owner service access exists yet.
 b=peer_count();quiet(b)
 other={'email':'ocpp-other@example.invalid','password':'Aa9!'+secrets.token_hex(12)}
 api('POST','/api/v1/user',admin,{**other,'name':'OCPP synthetic foreign','phone_number':'2025550101','remark':'isolated fixture'})
 ot=login(other);assert tenant_id(admin,other['email'])!=st['owner']
 pid=api('GET','/api/v1/service/plugin/info',tenant,query={'service_identifier':'ocpp'})['id']
 form=api('GET','/api/v1/service/access/voucher/form',tenant,query={'service_plugin_id':pid});text=json.dumps(form);assert 'owner_reference' in text and 'own_device_authorized' in text and 'bridge_url' not in text and 'api_token' not in text
 wrong=access(tenant,pid,'wrong',st['wrong']);opt=access(tenant,pid,'optout',st['ref'],False);copied=access(ot,pid,'copied',st['ref'])
 assert not discover(tenant,wrong[1]) and not discover(tenant,opt[1]) and not discover(ot,copied[1]);quiet(b)
 try:foreign=bind(ot,copied[0],config(ot,'foreign fixture'))
 except RuntimeError:foreign=None
 if foreign:quiet(b);foreign_no_data(ot,foreign['id']);api('DELETE','/api/v1/device/'+foreign['id'],ot)
 quiet(b);gate('wrong optout and copied foreign binding no bridge or data')
 st.update({'pid':pid,'other':other,'wrong_id':wrong[0],'opt_id':opt[0],'foreign_id':copied[0]});save_private(STATE,st)
elif phase=='initial':
 st=read_private(STATE);ot=login(st['other']);ts=(FIX/'first-ts').read_text();wait(lambda:snapshot(True,7200,ts))
 aid,enc=access(tenant,st['pid'],'owned fixture',st['ref'])
 def found():
  items=discover(tenant,enc)
  return next((v for v in items if v.get('device_number')==EXT),None)
 hit=wait(found);assert json.loads(hit['protocol_config'])==PROTO;redact(hit,st)
 rows=discover(ot,json.dumps({'owner_reference':st['ref'],'own_device_authorized':True},separators=(',',':')))
 assert len(rows)<=1 and all(v['device_number']==EXT and json.loads(v['protocol_config'])==PROTO for v in rows)
 d=bind(tenant,aid,config(tenant,'OCPP synthetic'));actual='svc-'+hashlib.sha256((st['owner']+':'+aid+':'+EXT).encode()).hexdigest()[:32]
 assert d['device_number']==actual and d['tenant_id']==st['owner'] and d['service_access_id']==aid
 st.update({'device':d['id'],'aid':aid});save_private(STATE,st);gate('official discovery and owner bind')
elif phase=='first-read':
 st=read_private(STATE);d=st['device'];ot=login(st['other'])
 wait(lambda:current(tenant,d,7200));wait(lambda:values(history(tenant,d),7200));wait(lambda:online(tenant,d,1));foreign_no_data(ot,d)
 time.sleep(15);base=canonical(history(tenant,d));time.sleep(25);assert canonical(history(tenant,d))==base and current(tenant,d,7200)
 st['history']=base;save_private(STATE,st);gate('actual current history online and connected cached meter stable')
elif phase=='offline':
 st=read_private(STATE);ts=(FIX/'first-ts').read_text();d=st['device'];wait(lambda:snapshot(False,7200,ts));wait(lambda:online(tenant,d,0))
 time.sleep(25);assert canonical(history(tenant,d))==st['history'] and current(tenant,d,7200);gate('station offline bridge alive no new old meter')
elif phase=='replay':
 st=read_private(STATE);ts=(FIX/'first-ts').read_text();d=st['device'];wait(lambda:snapshot(True,7200,ts));wait(lambda:online(tenant,d,1))
 time.sleep(25);assert canonical(history(tenant,d))==st['history'] and current(tenant,d,7200);gate('reconnect equal source timestamp no new meter')
elif phase=='fresh':
 st=read_private(STATE);ts=(FIX/'fresh-ts').read_text();d=st['device'];wait(lambda:snapshot(True,5000,ts));wait(lambda:current(tenant,d,5000));wait(lambda:values(history(tenant,d),5000));wait(lambda:online(tenant,d,1))
 assert len(canonical(history(tenant,d))[POWER])>len(st['history'][POWER]);gate('genuinely newer source sample actual current history')
elif phase=='cleanup':
 st=read_private(STATE);ot=login(st['other']);d=st['device'];api('DELETE','/api/v1/device/'+d,tenant)
 wait(lambda:api('GET','/api/v1/device',tenant,query={'service_access_id':st['aid'],'page':1,'page_size':100})['total']==0,90)
 for aid in (st['aid'],st['wrong_id'],st['opt_id']):api('DELETE','/api/v1/service/access/'+aid,tenant)
 api('DELETE','/api/v1/service/access/'+st['foreign_id'],ot);time.sleep(35);quiet(peer_count(),25)
 ep='/api/v1/plugin/installs/'+st['iid'];api('POST',ep+'/disable',admin,{})
 wait(lambda:(lambda r:r['desired']=='disabled' and r['state']=='installed')(api('GET',ep,admin)),90);assert not run('docker','ps','-q','--filter','id='+st['cid']).strip()
 gate('owner revoke quiet candidate peer and normal disable')
else:raise ValueError('unknown phase')
