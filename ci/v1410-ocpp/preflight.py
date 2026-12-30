"""Default HOLD until root explicitly reviews test-only OCPP stock CI."""
import hashlib,json,os,pathlib,re,subprocess,sys
BRANCH='sam/tp819-ocpp-monitor-freshness';REPO='ThingsPanel/thingspanel-plugin-ocpp'
META={'OCPP_OWNER_TENANT_ID':False,'OCPP_OWNER_REFERENCE_SECRET':True,'OCPP_OWNER_SOURCE_ID':False,'OCPP_OWNER_STATION_ID':True,'OCPP_OWNER_PROTOCOL':False,'OCPP_OWNER_BRIDGE_ORIGIN':True,'OCPP_OWNER_BRIDGE_TOKEN':True}
def digest(p):return hashlib.sha256(pathlib.Path(p).read_bytes()).hexdigest()
def checked(p):
 if p.get('state')!='REVIEWED_STOCK_CANDIDATE':raise ValueError('HOLD: OCPP Actions and exact isolated test require owner/root review')
 if p.get('candidate_commit')!='5df27f36ff1925394ab67f7bd8db2d1144604028' or p.get('candidate_tree')!='292539f7e7e1f955e66733a6e09dddbbdfb5c8d4' or p.get('fixture_ip')!='172.31.219.240' or p.get('fixture_port')!=9220:raise ValueError('wrong exact candidate or private peer')
 for k in ('catalog_sha256','fixture_source_sha256','cli_sha256','contract_review_sha256'):
  if not re.fullmatch('[0-9a-f]{64}',p.get(k,'')):raise ValueError(k)
 return p
def runtime_guard():
 e=os.environ
 if e.get('GITHUB_ACTIONS')!='true' or e.get('RUNNER_OS')!='Linux' or e.get('RUNNER_ARCH')!='X64' or os.geteuid()!=0:raise ValueError('not disposable Linux runner')
 if e.get('RUNNER_ENVIRONMENT')!='github-hosted' or e.get('GITHUB_EVENT_NAME')!='pull_request' or e.get('GITHUB_REPOSITORY')!=REPO or e.get('GITHUB_HEAD_REF')!=BRANCH:raise ValueError('not exact OCPP PR runner')
 pr=json.loads(pathlib.Path(e['GITHUB_EVENT_PATH']).read_text())['pull_request']
 if pr['number']!=2 or pr.get('draft') is not True or pr['head']['ref']!=BRANCH or pr['base']['ref']!='main' or pr['head']['repo']['full_name']!=REPO:raise ValueError('not draft PR2')
 project=e.get('TP819_PROJECT','')
 if not re.fullmatch(r'tp819-ci-[0-9]+-[0-9]+',project):raise ValueError('bad project')
 for k,s in [('TP819_LAB_DIR','stack'),('TP819_EVIDENCE','evidence')]:
  if e.get(k)!=str(pathlib.Path(e['RUNNER_TEMP'])/project/s):raise ValueError('bad path')
def local_files(p,source,review=None):
 if review is not None and digest(review)!=p.get('contract_review_sha256'):raise ValueError('contract review hash')
 r=pathlib.Path(source)
 git=lambda *a:subprocess.check_output(['git','-C',str(r),*a],text=True).strip()
 if git('rev-parse','HEAD')!=p['candidate_commit'] or git('show','-s','--format=%T','HEAD')!=p['candidate_tree'] or git('status','--porcelain'):raise ValueError('source not clean exact commit')
 for k,f in [('catalog_sha256','plugin-catalog-entry.example.json'),('fixture_source_sha256','testdata/ocpp16.jsonl'),('cli_sha256','cli.go')]:
  if digest(r/f)!=p[k]:raise ValueError('source hash '+k)
 c=json.loads((r/'plugin-catalog-entry.example.json').read_text())
 if c['id']!='ocpp' or c['version']!='2.0.0' or c['kind']!='service' or c['platform']['service_identifier']!='ocpp' or c['identity']['token_env']!='TP_PLUGIN_RUNTIME_TOKEN' or c['platform']['service_plugin']['service_type']!=2:raise ValueError('service identity')
 if set(c['env_user'])!=set(META):raise ValueError('owner fields')
 for k,secret in META.items():
  f=c['env_user'][k]
  if f['secret'] is not secret or f['required'] is not True or 'default' in f:raise ValueError('owner field meta')
if __name__=='__main__':
 try:
  p=checked(json.loads(pathlib.Path(sys.argv[1]).read_text()));runtime_guard();local_files(p,sys.argv[2],sys.argv[3]);print('PASS exact OCPP stock test preflight')
 except (ValueError,KeyError,OSError,IndexError,subprocess.SubprocessError) as e:print('HOLD preflight:',str(e),file=sys.stderr);sys.exit(2)
