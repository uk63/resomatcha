#!/usr/bin/env python3
"""Optional PiPedal UI hotfix. Run check first. Never restarts audio."""
import argparse
import re
from html.parser import HTMLParser
import hashlib
import os
from pathlib import Path
import stat
import tempfile
import ctypes as ct
import fcntl
import gzip
import io
import zipfile
from contextlib import ExitStack

ROOT = Path('/etc/pipedal/react')
STORE = Path('/var/backups/resomatcha-plot')
ASSET = BACKUP = None
TAG = '/*RESOMATCHA_PLOT_FIX_1*/'
HOOK = """
;if(t==="urn:resomatcha:sourceProfile"||t==="urn:resomatcha:targetProfile")
 window.dispatchEvent(new CustomEvent("resomatcha-profile-change-v1",{detail:e}));
"""
METHODS = """
/*RESOMATCHA_PLOT_FIX_1*/
resomatchaOff(){
 const s=this.resomatchaPlot;
 if(!s)return;
 this.resomatchaPlot=null;
 window.removeEventListener("resomatcha-profile-change-v1",s.path);
 for(const timer of s.timers)clearTimeout(timer);
 if(s.state)this.model.removeLv2StateChangedListener(s.state);
 if(s.watch)this.model.cancelMonitorPatchProperty(s.watch);
}
resomatchaOn(){
 this.resomatchaOff();
 const uri=this.getPropertyUri(),id=this.props.instanceId;
 if(!this.mounted||uri!=="urn:resomatcha:frequencyResponse")return;
 const s=this.resomatchaPlot={timers:[],seq:0};
 const live=()=>this.mounted&&this.resomatchaPlot===s&&this.props.instanceId===id;
 const draw=v=>{
   if(!live()||v?.otype_!=="Vector"||v.vtype_!=="Float"||
      !Array.isArray(v.value)||v.value.length!==196||!v.value.every(Number.isFinite))return;
   this.onFrequencyResponseUpdated(v.value);
 };
 s.fetch=()=>{
   if(!live())return;
   if(s.busy){s.again=true;return}
   const ticket=++s.seq;
   let timer;
   const finish=()=>{
     clearTimeout(timer);
     if(!live()||s.busy!==ticket)return;
     s.busy=0;
     if(s.again){s.again=false;s.fetch()}
   };
   s.busy=ticket;
   timer=setTimeout(finish,1500);
   Promise.resolve().then(()=>live()&&this.model.getPatchProperty(id,uri))
     .then(v=>{if(s.busy===ticket&&s.seq===ticket&&!s.again)draw(v)})
     .catch(()=>{}).finally(finish);
 };
 s.path=e=>{
   if(!live()||e.detail!==id)return;
   ++s.seq;
   for(const timer of s.timers)clearTimeout(timer);
   s.timers=[120,450,1200].map(ms=>setTimeout(s.fetch,ms));
 };
 window.addEventListener("resomatcha-profile-change-v1",s.path);
 s.state=this.model.addLv2StateChangedListener(id,s.fetch);
 s.watch=this.model.monitorPatchProperty(id,uri,(instance,key,v)=>{
   if(!live()||instance!==id||key!==uri)return;
   if(v?.otype_==="Vector"&&v.vtype_==="Float"&&Array.isArray(v.value)&&v.value.length===196&&v.value.every(Number.isFinite)){
     ++s.seq;
     draw(v);
   }
 });
}
"""

def sha(data):
    return hashlib.sha256(data).hexdigest()


class Scripts(HTMLParser):
    def __init__(self):
        super().__init__()
        self.assets = set()

    def handle_starttag(self, tag, attrs):
        if tag != 'script':
            return
        a = dict(attrs)
        src = (a.get('src') or '').split('?',1)[0].split('#',1)[0]
        match = re.fullmatch(r'(?:\./|/)?(assets/[A-Za-z0-9_.-]{1,140}\.js)',src)
        if match:
            self.assets.add((match[1], 'integrity' in a))


def discover():
    index = ROOT / 'index.html'
    if index.resolve()!=index or not index.is_file() or index.stat().st_size>2**20:
        raise ValueError('Missing or unsupported PiPedal index.html.')
    parser = Scripts()
    parser.feed(index.read_text(encoding='utf-8'))
    candidates = []
    for name, integrity in sorted(parser.assets):
        js = ROOT / name
        if js.resolve()!=js or not js.is_file() or not 0 < js.stat().st_size <= LIMIT:
            raise ValueError('Unsafe or missing script: '+name)
        data = js.read_bytes()
        if b'updateAllWaveShapes' in data and b'onFrequencyResponseUpdated' in data:
            if integrity:
                raise ValueError('Asset uses integrity metadata. Manual review required.')
            candidates.append(js)
    if len(candidates)!=1:
        raise ValueError('No unique frequency plot entry script. Split or unknown build. No changes.')
    return candidates[0]


ID = r'[A-Za-z_$][A-Za-z0-9_$]*'


def shape(block):
    # Only abstract minifier identifiers. Preserve member names, object keys,
    # method names, JS keywords, literals, operators and token ordering.
    seen = {}
    fixed = {'class','extends','constructor','super','this','let','var','const',
             'if','else','return','new','Math','for','null','true','false',
             'model','pathRef','customizationId','mounted','requestOutstanding',
             'requestDeferred','dbMinDefault','dbMaxDefault','dbTickSpacingOpt',
             'MIN_DB_AF','fMin','fMax','logMin','logMax','xMin','yMin','yMax',
             'dbTickSpacing','handleNotifyPathPatchPropertyChanged'}
    def canonical(m):
        token = m[0]
        if (token.startswith(chr(96)) or token in fixed or
            block[m.end():m.end()+1] in ('(',':') or
            (m.start() and block[m.start()-1] in '.0123456789')):
            return token
        return seen.setdefault(token, '@'+str(len(seen)))
    return sha(re.sub(chr(96)+'[^'+chr(96)+']*'+chr(96)+'|'+ID,canonical,block).encode())


def structures(text):
    marker = 'onFrequencyResponseUpdated('
    key = 'updateAllWaveShapes(){'
    if text.count(key)!=1:
        raise ValueError('Unknown or ambiguous update method. No changes.')
    pos = text.index(key)
    prefix = text[max(0,pos-12000):pos]
    classes = list(re.finditer(ID+'='+ID+r'\(class extends '+ID+r'\.Component\{',prefix))
    if not classes or marker not in prefix:
        raise ValueError('Unknown frequency plot structure. No changes.')
    start = pos-len(prefix)+classes[-1].start()
    end = text.find('currentPath='+chr(96)*2+';majorGridLine',pos,pos+6000)
    if end<0:
        raise ValueError('Unknown plot boundary. No changes.')
    c = text[text.index("class extends ",start,pos):end]
    if any(k in c for k in ('.monitorPatchProperty(','.addLv2StateChangedListener(')):
        raise ValueError('POSSIBLE_NATIVE_SUPPORT: existing listener found. Test UI without patch.')
    path_handler = re.compile(r'handleNotifyPathPatchPropertyChanged\(('+ID+'),('+ID+'),('+ID+r')\)\{[^{}]{1,500}\}(?=handleNotifyPatchProperty\()')
    matches = list(path_handler.finditer(text))
    if len(matches)!=1:
        raise ValueError('Unknown or ambiguous path handler. No changes.')
    p = matches[0][0]
    if shape(c)!='a713c40262c459a9bcc80ec591756c96a93b60f85f1c92abbdfdebb2fc8aceb4' or shape(p)!='68839203392371408fdb1b1ad4a3e4b1fd138367f761d77bc98fe6598f26c0c3':
        raise ValueError('Unsupported structure. No changes. Plot '+shape(c)+' path '+shape(p))
    return c,p,matches[0].groups()


def patch(data):
    text = data.decode('utf-8')
    if TAG in text:
        raise ValueError('Already patched.')
    c,p,(instance,prop,_) = structures(text)
    ready = re.search(r"this\.model\.state\.get\(\)===("+ID+r")\.Ready",c)[1]
    hook = HOOK.replace("t===",prop+"===").replace("detail:e", "detail:"+instance)
    for method in ('addLv2StateChangedListener(', 'removeLv2StateChangedListener(',
                   'monitorPatchProperty(', 'cancelMonitorPatchProperty('):
        if method not in text:
            raise ValueError('Missing PiPedal listener API: '+method)
    new = c
    for old, replacement in [
        ('componentDidMount(){this.mounted=!0,','componentDidMount(){this.mounted=!0,this.resomatchaOn(),'),
        ('componentWillUnmount(){','componentWillUnmount(){this.resomatchaOff();'),
        ('componentDidUpdate(){}', METHODS+'''
componentDidUpdate(prev){
 if(prev.instanceId!==this.props.instanceId||prev.propertyName!==this.props.propertyName){
   this.resomatchaOn(); if(this.resomatchaPlot)this.resomatchaPlot.fetch();
 }
}'''),
        ('onStateChanged(){this.model.state.get()===Qg.Ready&&(',
         'onStateChanged(){this.model.state.get()===Qg.Ready&&(this.resomatchaOn(),'),
        ('updateAllWaveShapes(){','updateAllWaveShapes(){if(this.resomatchaPlot)return this.resomatchaPlot.fetch();')
    ]:
        if 'Qg.Ready' in old:
            old=old.replace('Qg.Ready',ready+'.Ready')
            replacement=replacement.replace('Qg.Ready',ready+'.Ready')
        if new.count(old)!=1:
            raise ValueError('Component mismatch')
        new=new.replace(old,replacement)
    return text.replace(c,new).replace(p,p[:-1]+hook+'}').encode()


EXTS = ('', '.gz', '.br', '.zst', '.zstd')
LIMIT = 32 * 1024 * 1024


def codec(ext, data, size=None):
    """size specifies the exact expected decoded length. None requests encoding."""
    if not ext:
        return data
    if ext == '.gz':
        if size is None:
            return gzip.compress(data, compresslevel=9, mtime=0)
        with gzip.GzipFile(fileobj=io.BytesIO(data)) as stream:
            return stream.read(size + 1)
    S, P, I = ct.c_size_t, ct.c_void_p, ct.c_int
    def func(lib, name, result, *args):
        f = getattr(lib, name)
        f.argtypes = args
        f.restype = result
        return f
    try:
        if ext == '.br':
            if size is None:
                lib = ct.CDLL('libbrotlienc.so.1')
                bound = func(lib,'BrotliEncoderMaxCompressedSize',S,S)(len(data))
                buf = ct.create_string_buffer(bound)
                count = S(bound)
                fn = func(lib,'BrotliEncoderCompress',I,I,I,I,S,P,ct.POINTER(S),P)
                ok = fn(6,22,0,len(data),data,ct.byref(count),buf)
            else:
                lib = ct.CDLL('libbrotlidec.so.1')
                buf = ct.create_string_buffer(size)
                count = S(size)
                fn = func(lib,'BrotliDecoderDecompress',I,S,P,ct.POINTER(S),P)
                ok = fn(len(data),data,ct.byref(count),buf)
            if ok != 1:
                raise ValueError('Brotli conversion failed or unexpected decoded length')
            return buf.raw[:count.value]
        lib = ct.CDLL('libzstd.so.1')
        if size is None:
            bound = func(lib,'ZSTD_compressBound',S,S)(len(data))
            buf = ct.create_string_buffer(bound)
            n = func(lib,'ZSTD_compress',S,P,S,P,S,I)(buf,bound,data,len(data),6)
        else:
            buf = ct.create_string_buffer(size)
            n = func(lib,'ZSTD_decompress',S,P,S,P,S)(buf,size,data,len(data))
        if func(lib,'ZSTD_isError',ct.c_uint,S)(n):
            raise ValueError('Zstandard conversion failed or unexpected decoded length')
        return buf.raw[:n]
    except OSError as exc:
        package = 'libbrotli1' if ext == '.br' else 'libzstd1'
        raise ValueError(f'{ext} library unavailable. Check {package}: {exc}') from exc


def path(ext):
    return Path(str(ASSET)+ext)


def snapshot():
    result = {}
    for ext in EXTS:
        file = path(ext)
        if ext and not os.path.lexists(file):
            continue
        if file.resolve()!=file or not file.is_file() or not 0 < file.stat().st_size <= LIMIT:
            raise ValueError(f'Expected regular file missing, symlinked or oversized: {file}')
        result[ext] = file.read_bytes()
    return result


def verify(files):
    for ext, data in files.items():
        if codec(ext, data, len(files[''])) != files['']:
            raise ValueError(f'{path(ext).name} does not match JS. No changes.')
        

def prepare(files):
    verify(files)
    js = patch(files[''])
    output = {ext:codec(ext,js) for ext in files}
    verify(output)
    return output


def sync_dir(folder):
    fd = os.open(folder,os.O_RDONLY|os.O_DIRECTORY)
    try:
        os.fsync(fd)
    finally:
        os.close(fd)


def save_backup(original, changed):
    fd, name = tempfile.mkstemp(dir=BACKUP.parent)
    try:
        with os.fdopen(fd,'wb') as f:
            with zipfile.ZipFile(f,'w') as z:
                for prefix, group in [('original',original),('patched',changed)]:
                    for ext, data in group.items():
                        z.writestr(prefix+'/'+path(ext).name,data)
            f.flush()
            os.fsync(f.fileno())
        os.link(name,BACKUP)
        sync_dir(BACKUP.parent)
    finally:
        Path(name).unlink(missing_ok=True)


def load_backup(current):
    if not BACKUP.is_file() or BACKUP.is_symlink() or BACKUP.stat().st_uid!=0 or BACKUP.stat().st_mode&0o022:
        raise ValueError('Missing or unsafe backup.')
    with zipfile.ZipFile(BACKUP) as z:
        names = [p+'/'+path(e).name for p in ('original','patched') for e in current]
        if sorted(z.namelist())!=sorted(names):
            raise ValueError('Asset list differs from backup. No changes.')
        original,changed = [{e:z.read(p+'/'+path(e).name) for e in current}
                            for p in ('original','patched')]
    if patch(original['']) != changed['']:
        raise ValueError('Unexpected backup version.')
    for ext, data in current.items():
        if data not in (original[ext],changed[ext]):
            raise ValueError(f'{path(ext).name} changed externally. Refusing overwrite.')
    return original,changed


def stage(stack,file,data):
    st = file.stat()
    fd,name = tempfile.mkstemp(dir=file.parent,prefix='.resomatcha-')
    tmp = Path(name)
    stack.callback(tmp.unlink, missing_ok=True)
    with os.fdopen(fd,'wb') as f:
        f.write(data)
        f.flush()
        os.fchown(f.fileno(),st.st_uid,st.st_gid)
        os.fchmod(f.fileno(),stat.S_IMODE(st.st_mode))
        os.fsync(f.fileno())
    if tmp.read_bytes()!=data:
        raise ValueError('Staged file verification failed.')
    return tmp


def publish(current,target):
    with ExitStack() as stack:
        pending = [e for e in current if current[e]!=target[e]]
        staged = {e:stage(stack,path(e),target[e]) for e in pending}
        undo = {e:stage(stack,path(e),current[e]) for e in pending}
        if discover()!=ASSET or snapshot()!=current:
            raise ValueError('Concurrent change. No files replaced.')
        done = []
        try:
            for e in pending:
                os.replace(staged[e],path(e))
                done.append(e)
            sync_dir(ASSET.parent)
            if snapshot()!=target:
                raise ValueError('Post-write verification failed.')
        except BaseException:
            failed=[]
            for e in reversed(done):
                try:
                    if path(e).read_bytes()!=target[e]:
                        raise ValueError('Concurrent modification')
                    os.replace(undo[e],path(e))
                except (OSError,ValueError):
                    failed.append(path(e).name)
            if failed:
                raise ValueError(f'Incomplete rollback: {failed}. Inspect backup {BACKUP}')
            raise


def choose_backup(current):
    # Use the main file as the generation key. A partly installed set can be
    # restored if each member still matches one of the saved versions.
    digest = sha(current[''])
    matches = []
    legacy = STORE / (ASSET.name+'.v2.zip')
    candidates = [legacy] + list(STORE.glob(ASSET.name+'.*.zip'))
    for file in set(candidates):
        if not os.path.lexists(file):
            continue
        if file.is_symlink() or not file.is_file() or file.stat().st_uid!=0 or file.stat().st_mode&0o022:
            raise ValueError('Unsafe backup file.')
        with zipfile.ZipFile(file) as z:
            for group in ('original','patched'):
                name = group+'/'+ASSET.name
                if z.getinfo(name).file_size>LIMIT:
                    raise ValueError('Backup entry too large.')
                if sha(z.read(name)) == digest:
                    matches.append(file)
                    break
    if len(matches)>1:
        raise ValueError('Multiple matching backups. Inspect before changing files.')
    if matches:
        return matches[0]
    if TAG.encode() in current['']:
        raise ValueError('Matching backup not found. Refusing to replace patched JS.')
    return STORE / (ASSET.name+'.'+digest+'.zip')


def run(action):
    global ASSET,BACKUP
    ASSET=discover()
    print('PiPedal asset:', ASSET.name)
    files=snapshot()
    print('Current JS SHA256:',sha(files['']))
    print('Assets:',', '.join(path(e).name for e in files))
    if action=='check':
        if TAG.encode() in files['']:
            verify(files)
            print('PATCHED: marker present, compressed assets match.')
        else:
            prepare(files)
            print('READY: compatible structure and compression verified. No changes.')
            print('Runtime validation:', '2.1.113 original build' if sha(files[''])=='8ad5412deb848582a691c58ec9b602106481f758a76f9d15422f4d1403df602c' else 'not verified for this build')
        return
    if os.geteuid()!=0:
        raise ValueError('Run apply/restore with sudo.')
    BACKUP=STORE / "pending"
    BACKUP.parent.mkdir(mode=0o700,parents=True,exist_ok=True)
    st=BACKUP.parent.stat()
    if BACKUP.parent.resolve()!=BACKUP.parent or st.st_uid!=0 or st.st_mode&0o022:
        raise ValueError('Unsafe backup directory.')
    with ExitStack() as stack:
        lock = os.open(BACKUP.parent,os.O_RDONLY|os.O_DIRECTORY)
        stack.callback(os.close,lock)
        fcntl.flock(lock,fcntl.LOCK_EX|fcntl.LOCK_NB)
        files=snapshot()
        if discover()!=ASSET:
            raise ValueError('Entry script changed during operation.')
        BACKUP=choose_backup(files)
        if not os.path.lexists(BACKUP):
            if action=='restore':
                raise ValueError('No matching backup. No changes.')
            save_backup(files,prepare(files))
        original,changed=load_backup(files)
        if action=='apply':
            verify(changed)
        print('Backup:',BACKUP)
        publish(files,changed if action=='apply' else original)
        print(action,'OK. Reload browser without cache.')


if __name__=='__main__':
    ap=argparse.ArgumentParser(description=__doc__)
    ap.add_argument('action',choices=['check','apply','restore'],nargs='?',default='check')
    try:
        run(ap.parse_args().action)
    except (OSError,ValueError,KeyError,EOFError,zipfile.BadZipFile) as e:
        ap.error(str(e))
