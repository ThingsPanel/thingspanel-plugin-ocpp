"""Pinned native package only; offline verification before load, no candidate rebuild."""
import hashlib,json,os,pathlib,re,sys,tempfile,zipfile,subprocess
from preflight import runtime_guard
sys.path.insert(0,str(pathlib.Path(__file__).resolve().parent.parent/'ocpp-package'))
from verify import archive_meta,parse,source_expected,source_licenses,file_tree
def sha(p):return hashlib.sha256(P(p).read_bytes()).hexdigest()
def cmd(*a):return subprocess.check_output(a,text=True,stderr=subprocess.DEVNULL,timeout=60).strip()
def cp(cid,src,dst):
    dst=P(dst);dst.parent.mkdir(parents=True,exist_ok=True)
    subprocess.run(['docker','cp',cid+':'+src,str(dst)],check=True,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL,timeout=60)
P=pathlib.Path
ARCHIVE='ocpp-image-linux-amd64.tar'
EVIDENCE='package-evidence.json'
ZIP='b5ce2971be866f2478f959da45300320781c6f5a11bc154068c06f761cf1b6be'
EVI='6e00103181e6500f52db46f440c3f82541bd600e87f3b93b1910b897442b44fc'
TAR='de455d585c588401f58f0a6f2dea5e27eb8c0dd116f222cd93ff154030a85da6'
IMAGE='sha256:3ded86a0e592d5d898f176ca7edbaf976c9c78186a18a3c687c8732918b200a2'
MANIFEST='sha256:68262f260153150933e119aa348db4649259615fb5931af8a763035eaf6fe5f2'
APP='sha256:7bda5884044279385b1aea8b81d413c58316ad5537cec2c8d8173a8a9844f3d2'
TAG='ocpp:review-amd64-52678534900-1'
SOURCE='5df27f36ff1925394ab67f7bd8db2d1144604028'
TREE='292539f7e7e1f955e66733a6e09dddbbdfb5c8d4'
def evidence(path,source):
    assert path.is_file() and not path.is_symlink() and sha(path)==EVI
    e=parse(path.read_bytes())
    assert (e['source'],e['source_tree'],e['workflow_revision'],e['run_id'],e['attempt'],e['architecture'],e['tag'])==(SOURCE,TREE,'59deea66026f12386cd67e9a48b0be0f4448d509','52678534900','1','amd64',TAG)
    assert (e['image_id'],e['manifest_id'],e['app_sha256'],e['image_archive_sha256'],e['image_archive_size'])==(IMAGE,MANIFEST,APP,'sha256:'+TAR,12042240)
    wanted={k:v.removeprefix('sha256:') for k,v in e['license_file_sha256'].items()}
    assert len(wanted)==74 and all(re.fullmatch('[0-9a-f]{64}',x) for x in wanted.values())
    assert len(source_expected(source))==63
    assert len([k for k in wanted if k.startswith('go-toolchain/')])==11
    source_licenses(source,e['license_file_sha256'])
    assert e['base']['build']['go_version']=='1.26.12'
    return e
def validate(zip_path,source,out):
    assert zip_path.is_file() and not zip_path.is_symlink() and zip_path.stat().st_size==4343103 and sha(zip_path)==ZIP
    out.mkdir(mode=0o700)
    with zipfile.ZipFile(zip_path,'r') as z:
        assert sorted(z.namelist())==sorted([ARCHIVE,EVIDENCE])
        for name,maxsize in ((ARCHIVE,12042240),(EVIDENCE,32000)):
            item=z.getinfo(name)
            assert not item.is_dir() and 0<item.file_size<=maxsize
            (out/name).write_bytes(z.read(item))
    e=evidence(out/EVIDENCE,source)
    t=out/ARCHIVE
    assert t.stat().st_size==12042240 and sha(t)==TAR
    got=archive_meta(t,'amd64',TAG,e['app_sha256'],e['license_file_sha256'],e['base']['runtime']['diff_ids'])
    assert all(e[k]==v for k,v in got.items())
    return e
def load():
    runtime_guard()
    base=P(os.environ['TP819_LAB_DIR']).parent
    z=P(os.environ['RUNNER_TEMP'])/(os.environ['TP819_PROJECT']+'-native.zip')
    source=P(os.environ['TP819_SOURCE'])
    e=validate(z,source,base/'private/native')
    assert cmd('docker','image','ls','-q',TAG)==''
    cmd('docker','load','-i',str(base/'private/native'/ARCHIVE))
    x,=json.loads(cmd('docker','image','inspect',TAG))
    assert x['Id']==IMAGE and x['RootFS']['Layers']==e['rootfs_diff_ids']
    assert x['Os']=='linux' and x['Architecture']=='amd64' and x['Config']['User']=='65534:65534' and x['Config']['Entrypoint']==['/app']
    dest=os.environ['TP819_PROJECT']+'-ocpp:local'
    assert cmd('docker','image','ls','-q',dest)==''
    cmd('docker','tag',TAG,dest)
    assert cmd('docker','image','inspect',dest,'--format','{{.Id}}')==IMAGE
    print('PASS native artifact 18210657230 exact AMD64 OCI/config/archive/tag; no candidate rebuild')
def installed():
    runtime_guard()
    root=P(os.environ['TP819_LAB_DIR']);source=P(os.environ['TP819_SOURCE']);proj=os.environ['TP819_PROJECT']
    e=evidence(root.parent/'private/native'/EVIDENCE,source)
    cid=json.loads((root/'ocpp-private.json').read_text())['cid'];assert re.fullmatch('[0-9a-f]{64}',cid)
    x,=json.loads(cmd('docker','inspect',cid))
    assert x['State']['Running'] and x['Config']['User']=='65534:65534' and x['Image']==IMAGE
    assert x['HostConfig']['ReadonlyRootfs'] and 'ALL' in x['HostConfig']['CapDrop'] and not x['Mounts']
    assert cmd('docker','image','inspect',proj+'-ocpp:local','--format','{{.Id}}')==IMAGE
    with tempfile.TemporaryDirectory(dir=root.parent/'private') as tmp:
        t=P(tmp);final=t/'final';final.mkdir(mode=0o755);cp(cid,'/licenses/.',final);cp(cid,'/app',t/'app')
        actual=file_tree(final)
        assert actual==e['license_file_sha256'] and 'sha256:'+sha(t/'app')==APP
    print('PASS GATE native installed rootless package source=63 toolchain=11 total=74 app_sha256='+APP[7:]+' config='+IMAGE)
if __name__=='__main__':
    try:
        assert len(sys.argv)==2 and sys.argv[1] in ('load','installed')
        globals()[sys.argv[1]]()
    except Exception:
        print('FAIL NATIVE PACKAGE '+(sys.argv[1] if len(sys.argv)==2 and sys.argv[1] in ('load','installed') else 'preflight'))
        raise SystemExit(1) from None
