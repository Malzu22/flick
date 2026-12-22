"""Runs the real Flick.exe on Windows and checks that it is portable.

usage: python portable_test.py Flick.exe relay.exe screenshot-folder store-package-folder
"""
import ctypes, glob, hashlib, json, os, shutil, subprocess, sys, tempfile, threading, time, urllib.request
from ctypes import wintypes

exe, relay_exe, shots, store = map(os.path.abspath, sys.argv[1:5])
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


U = ctypes.WinDLL('user32', use_last_error=True)
U.FindWindowW.restype = wintypes.HWND
U.SendMessageW.argtypes = [wintypes.HWND, wintypes.UINT, wintypes.WPARAM, ctypes.c_void_p]
U.PostMessageW.argtypes = [wintypes.HWND, wintypes.UINT, wintypes.WPARAM, wintypes.LPARAM]


def pick(d, mode, title, text, picture=None):
    """Clicks through Windows' file picker: types text and presses OK, or cancels."""
    got = {}

    def ask():
        try:
            got['r'] = call(d, 'pick', {'mode': mode}).get('sources')
        except Exception as e:
            got['r'] = 'error: %s %s' % (e, getattr(e, 'read', lambda: '')())
    th = threading.Thread(target=ask)
    th.start()
    h = None
    for _ in range(100):
        h = U.FindWindowW('#32770', title)
        if h:
            break
        time.sleep(0.1)
    if not h:
        th.join(5)
        return 'the picker never opened: %s' % got
    time.sleep(1.5)
    if picture:
        shot(picture)
    if text is None:
        U.PostMessageW(h, 0x111, 2, 0)
    else:
        edits = []
        PROC = ctypes.WINFUNCTYPE(wintypes.BOOL, wintypes.HWND, wintypes.LPARAM)

        def each(c, _):
            b = ctypes.create_unicode_buffer(64)
            U.GetClassNameW(wintypes.HWND(c), b, 64)
            if b.value == 'Edit' and U.IsWindowVisible(wintypes.HWND(c)):
                edits.append(c)
            return True
        U.EnumChildWindows(wintypes.HWND(h), PROC(each), 0)
        for e in edits:
            U.SendMessageW(e, 0xC, 0, ctypes.cast(ctypes.c_wchar_p(text), ctypes.c_void_p))
        time.sleep(0.5)
        # A typed folder is opened by the first click and chosen by the second.
        for _ in range(3):
            U.PostMessageW(h, 0x111, 1, 0)
            th.join(4)
            if not th.is_alive():
                break
        else:
            U.PostMessageW(h, 0x111, 2, 0)
            th.join(5)
            return 'stayed open'
    th.join(20)
    return got.get('r', 'no answer')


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

# 1b. Windows' own file picker, no helper scripts
data = open(exe, 'rb').read().lower()
check('no PowerShell or script hosts in the program', not [w for w in (b'powershell', b'encodedcommand', b'rundll32', b'cmd.exe') if w in data])
f = os.path.join(SRC, 'Fotos ñ تجربة', 'set3', 'img_3.jpg')
r = pick(A, 'files', 'Choose files to send', f, 'windows-0-picker.png')
check('file picker', isinstance(r, list) and len(r) == 1 and r[0]['ref'].lower() == f.lower() and r[0]['size'] == 3 * 313, r)
r = pick(A, 'files', 'Choose files to send', None)
check('file picker cancelled', not r, r)
f = os.path.join(SRC, 'Fotos ñ تجربة')
r = pick(A, 'folder', 'Choose folders to send', f)
check('folder picker', isinstance(r, list) and len(r) == 1 and r[0]['ref'].lower() == f.lower() and r[0]['dir'], r)
info = ps("(Get-Item '%s').VersionInfo | ForEach-Object { $_.ProductName + ' ' + $_.FileVersion }" % exe)
check('app details in the file', info.startswith('Flick 1.'), info)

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
# 8. the Microsoft Store version (registered for development, as the Store would install it)
pkg = os.path.join(W, 'package')
shutil.copytree(store, pkg)
shutil.copy(exe, os.path.join(pkg, 'Flick.exe'))
kits = sorted(glob.glob(r'C:\Program Files (x86)\Windows Kits\10\bin\10.*\x64\makeappx.exe'))
if kits:
    r = subprocess.run([kits[-1], 'pack', '/d', pkg, '/p', os.path.join(W, 'Flick.msix'), '/o'], capture_output=True, text=True)
    check('Store package builds', r.returncode == 0, r.stdout[-600:] if r.returncode else '%.1f MB' % (os.path.getsize(os.path.join(W, 'Flick.msix')) / 1e6))
ps(r"New-Item -Force HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\AppModelUnlock | New-ItemProperty -Force -Name AllowDevelopmentWithoutDevLicense -PropertyType DWORD -Value 1")
r = subprocess.run(['powershell', '-NoProfile', '-Command', "Add-AppxPackage -Register '%s'" % os.path.join(pkg, 'AppxManifest.xml')], capture_output=True, text=True)
pfn = ps("(Get-AppxPackage FlickTest).PackageFamilyName")
check('Store package installs', bool(pfn), r.stderr[-800:])
if pfn:
    home = os.path.join(LOCAL, 'Packages', pfn, 'LocalState', 'Flick')
    _inst = inst_file
    inst_file = lambda d: (os.path.join(home, 'instance.json') if os.path.exists(os.path.join(home, 'instance.json')) else None) if d == 'STORE' else _inst(d)
    subprocess.run(['explorer.exe', 'shell:AppsFolder\\%s!App' % pfn])
    for _ in range(200):
        if inst_file('STORE'):
            break
        time.sleep(0.1)
    check('Store version starts, data in its own folder', bool(inst_file('STORE')), home)
    if inst_file('STORE'):
        time.sleep(8)
        s = call('STORE', 'state')
        check('knows it is installed', s['installed'] and not s['portable'])
        check('Store version opens its window', bool(edge(pfn)))
        pb = start(B, '-no-window', '-port', '48556')
        sb = call(B, 'state')
        call('STORE', 'peer/add', {'address': '127.0.0.1:48556'})
        time.sleep(1)
        call(B, 'peer/trust', {'id': s['me']['id'], 'trusted': True})
        tid = call('STORE', 'send', {'targets': [sb['me']['id']], 'sources': [{'kind': 'path', 'ref': os.path.join(SRC, 'big.bin')}]})['ids'][0]
        t = wait('STORE', tid)
        check('Store version sends', t['state'] == 'done', t.get('error', ''))
        r = pick('STORE', 'files', 'Choose files to send', os.path.join(SRC, 'big.bin'))
        check('file picker in the Store version', isinstance(r, list) and len(r) == 1, r)
        shot('windows-3-store.png')
        print('info  firewall rules:', ps("(Get-NetFirewallRule -PolicyStore ActiveStore | Where-Object DisplayName -like '*Flick*' | ForEach-Object { $_.DisplayName + ' ' + $_.Direction + ' ' + $_.Action }) -join '; '"))
        call('STORE', 'quit', {})
        call(B, 'quit', {})
        time.sleep(4)
    ps("Get-AppxPackage FlickTest | Remove-AppxPackage")
    time.sleep(3)
    check('uninstalls completely', not (traces() - before) and not os.path.exists(home), traces() - before)

r = subprocess.run([r'C:\Program Files\Windows Defender\MpCmdRun.exe', '-Scan', '-ScanType', '3', '-File', exe, '-DisableRemediation'], capture_output=True, text=True)
print('info  Defender scan:', r.returncode, ' '.join((r.stdout + r.stderr).split())[-300:])

size = sum(os.path.getsize(os.path.join(a, f)) for a, _, fs in os.walk(moved) for f in fs)
print('folder size after use: %.1f MB' % (size / 1e6))
print('RESULT:', 'all passed' if not failed else 'FAILED: ' + ', '.join(failed))
sys.exit(1 if failed else 0)
