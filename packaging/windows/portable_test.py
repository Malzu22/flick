"""Runs the real Flick.exe on Windows and checks that it is portable.

usage: python portable_test.py Flick.exe relay.exe screenshot-folder
"""
import glob, hashlib, json, os, shutil, subprocess, sys, tempfile, time, urllib.request

exe, relay_exe, shots = map(os.path.abspath, sys.argv[1:4])
W = r'C:\flicktest'
APP, LOCAL, TEMP = os.environ['APPDATA'], os.environ['LOCALAPPDATA'], tempfile.gettempdir()
DL = os.path.join(os.path.expanduser('~'), 'Downloads', 'Flick')
failed = []
opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))


def check(name, ok, extra=''):
    print(('PASS  ' if ok else 'FAIL  ') + name, extra, flush=True)
    if not ok:
        failed.append(name)


def inst_file(d):
    f = glob.glob(os.path.join(d, 'Flick Data', 'PCs', '*', 'instance.json'))
    return f[0] if f else None


def call(d, path, body=None):
    i = json.load(open(inst_file(d)))
    r = urllib.request.Request(i['url'] + 'ui/' + path, data=None if body is None else json.dumps(body).encode(), method='GET' if body is None else 'POST')
    r.add_header('X-Flick-Token', i['token'])
    r.add_header('Content-Type', 'application/json')
    return json.loads(opener.open(r, timeout=60).read())


def start(d, *args):
    p = subprocess.Popen([os.path.join(d, 'Flick.exe'), *args], cwd=d)
    for _ in range(300):
        if inst_file(d):
            break
        time.sleep(0.1)
    time.sleep(1)
    return p


def ps(cmd):
    return subprocess.run(['powershell', '-NoProfile', '-Command', cmd], capture_output=True, text=True).stdout.strip()


def sha(p):
    h = hashlib.sha256()
    with open(p, 'rb') as f:
        for b in iter(lambda: f.read(1 << 20), b''):
            h.update(b)
    return h.hexdigest()


def tree(root):
    return {os.path.relpath(os.path.join(a, f), root): sha(os.path.join(a, f)) for a, _, fs in os.walk(root) for f in fs}


def traces():
    """Anything named after Flick in the places programs usually leave things."""
    out = set()
    for root in (APP, LOCAL, os.environ['ProgramData']):
        out |= {os.path.join(root, n) for n in os.listdir(root) if 'flick' in n.lower()}
    out |= {os.path.join(TEMP, n) for n in os.listdir(TEMP) if 'flick' in n.lower() or 'wormhole' in n.lower()}
    reg = ps(r"Get-ChildItem HKCU:\Software | Where-Object Name -match 'flick' | ForEach-Object Name")
    if reg:
        out.add(reg)
    return out


def shot(name):
    try:
        ps("Add-Type -AssemblyName System.Windows.Forms,System.Drawing; $b=[System.Windows.Forms.SystemInformation]::VirtualScreen; "
           "$i=New-Object System.Drawing.Bitmap $b.Width,$b.Height; $g=[System.Drawing.Graphics]::FromImage($i); "
           "$g.CopyFromScreen($b.X,$b.Y,0,0,$i.Size); $i.Save('%s')" % os.path.join(shots, name))
    except Exception as e:
        print('no screenshot', e)


def wait(d, tid, secs=180):
    end = time.time() + secs
    while time.time() < end:
        t = [t for t in call(d, 'state')['transfers'] if t['id'] == tid][0]
        if t['state'] in ('done', 'failed', 'cancelled', 'declined'):
            return t
        time.sleep(0.2)
    return t


def edge(d):
    return ps("Get-CimInstance Win32_Process -Filter \"Name='msedge.exe'\" | Where-Object { $_.CommandLine -like '*%s*' -and $_.CommandLine -notlike '*--type=*' } | ForEach-Object ProcessId" % d)


shutil.rmtree(W, ignore_errors=True)
shutil.rmtree(DL, ignore_errors=True)
A, B, SRC = (os.path.join(W, n) for n in ('Stick', 'Other PC', 'src'))
for d in (A, B, SRC):
    os.makedirs(d)
for d in (A, B):
    shutil.copy(exe, os.path.join(d, 'Flick.exe'))
with open(os.path.join(SRC, 'big.bin'), 'wb') as f:
    for _ in range(300):
        f.write(os.urandom(1 << 20))
for i in range(300):
    p = os.path.join(SRC, 'Fotos ñ تجربة', 'set%d' % (i % 7))
    os.makedirs(p, exist_ok=True)
    open(os.path.join(p, 'img_%d.jpg' % i), 'wb').write(os.urandom(i * 313))
before = traces()

# 1. start with a real window
pa = start(A)
pb = start(B, '-no-window', '-port', '48556')
sa, sb = call(A, 'state'), call(B, 'state')
check('runs in portable mode', sa['portable'] and sa['dataPath'].lower() == os.path.join(A, 'Flick Data').lower(), sa['dataPath'])
time.sleep(8)
check('window opened in Edge', bool(edge('Stick')))

# 2. transfer
call(A, 'peer/add', {'address': '127.0.0.1:48556'})
time.sleep(1)
call(B, 'peer/trust', {'id': sa['me']['id'], 'trusted': True})
call(A, 'peer/trust', {'id': sb['me']['id'], 'trusted': True})
call(A, 'settings', {'settings': {'name': 'My stick'}})
t0 = time.time()
tid = call(A, 'send', {'targets': [sb['me']['id']], 'sources': [{'kind': 'path', 'ref': os.path.join(SRC, 'big.bin')}, {'kind': 'path', 'ref': os.path.join(SRC, 'Fotos ñ تجربة'), 'dir': True}]})['ids'][0]
t = wait(A, tid)
check('file and folder sent', t['state'] == 'done', '%s %s %.1fs' % (t['state'], t.get('error', ''), time.time() - t0))
check('every byte identical', tree(SRC) == tree(DL))
shot('windows-1-sent.png')

# 3. folder by code: the temporary zip must not stay on the PC
relay = subprocess.Popen([relay_exe], stdout=subprocess.PIPE, text=True)
url = relay.stdout.readline().strip()
for d in (A, B):
    call(d, 'settings', {'settings': {'rendezvousUrl': url, 'transitRelay': '127.0.0.1:1'}})


def send_code():
    cid = call(A, 'code/send', {'sources': [{'kind': 'path', 'ref': os.path.join(SRC, 'Fotos ñ تجربة'), 'dir': True}]})['id']
    for _ in range(300):
        c = [t for t in call(A, 'state')['transfers'] if t['id'] == cid][0]
        if c.get('code') or c['state'] == 'failed':
            break
        time.sleep(0.1)
    return c


c = send_code()
rid = call(B, 'code/receive', {'code': c['code']})['id']
r = wait(B, rid)
check('folder by code', r['state'] == 'done' and tree(r['savedTo']) == tree(os.path.join(SRC, 'Fotos ñ تجربة')), r.get('error', ''))
time.sleep(1)
check('no temporary files after sending', not (traces() - before), traces() - before)
send_code()  # leave one waiting, then close the window with it cancelled below
for t in call(A, 'state')['transfers']:
    if t['state'] == 'waiting':
        call(A, 'transfer/cancel', {'id': t['id']})

# 4. closing the window ends the program quickly and lets go of the folder
t0 = time.time()
for pid in edge('Stick').split():
    ps('(Get-Process -Id %s).CloseMainWindow()' % pid)
try:
    pa.wait(30)
    check('quits after the window closes', True, '%.0fs' % (time.time() - t0))
except subprocess.TimeoutExpired:
    check('quits after the window closes', False)
    call(A, 'quit', {})
    pa.wait(15)
moved = os.path.join(W, 'Moved to another drive')
for i in range(20):
    try:
        os.rename(A, moved)
        break
    except OSError as e:
        err = e
        time.sleep(0.5)
check('folder can be moved right after', os.path.isdir(moved), '' if os.path.isdir(moved) else err)

# 5. same device, name, trust and history from the new place
if os.path.isdir(moved):
    pa = start(moved)
    s2 = call(moved, 'state')
    check('same identity after moving', s2['me']['id'] == sa['me']['id'])
    check('name, trusted devices and history kept', s2['me']['name'] == 'My stick' and any(p['trusted'] for p in s2['peers']) and len(s2['transfers']) >= 2)
    second = subprocess.Popen([os.path.join(moved, 'Flick.exe')])
    try:
        second.wait(10)
        check('second launch reuses the running one', True)
    except subprocess.TimeoutExpired:
        check('second launch reuses the running one', False)
    time.sleep(6)
    shot('windows-2-moved.png')
    # 6. killed while a code is waiting: Windows removes the zip itself
    A = moved
    send_code()
    during = traces() - before
    pa.kill()
    pa.wait()
    time.sleep(1)
    check('temporary file gone even if killed', not (traces() - before), 'during: %d, after: %s' % (len(during), traces() - before))
    ps("Get-CimInstance Win32_Process -Filter \"Name='msedge.exe'\" | Where-Object { $_.CommandLine -like '*Moved to another drive*' } | ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue }")
call(B, 'quit', {})
pb.wait(15)
relay.kill()

# 7. settings of version 1.0 are picked up, and the old folder is left alone
old = os.path.join(APP, 'Flick')
new = os.path.join(W, 'Upgrade')
os.makedirs(old)
os.makedirs(new)
shutil.copy(exe, os.path.join(new, 'Flick.exe'))
json.dump({'settings': {'name': 'Old name', 'downloadDir': DL, 'theme': 'dark', 'discoverable': True}, 'known': {}}, open(os.path.join(old, 'settings.json'), 'w'))
p = start(new, '-no-window')
s = call(new, 'state')
check('settings from 1.0 carried over', s['me']['name'] == 'Old name' and s['settings']['theme'] == 'dark' and s['settings']['downloadDir'].lower() == DL.lower(), s['settings']['downloadDir'])
call(new, 'quit', {})
p.wait(15)
check('old settings folder untouched', os.listdir(old) == ['settings.json'], os.listdir(old))
shutil.rmtree(old)

check('nothing left on the PC', not (traces() - before), traces() - before)
check('only received files in Downloads', '.flick-partial' not in os.listdir(DL), os.listdir(DL))
size = sum(os.path.getsize(os.path.join(a, f)) for a, _, fs in os.walk(moved) for f in fs)
print('folder size after use: %.1f MB' % (size / 1e6))
print('RESULT:', 'all passed' if not failed else 'FAILED: ' + ', '.join(failed))
sys.exit(1 if failed else 0)
