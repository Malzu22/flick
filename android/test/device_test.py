"""Installs the APK on an Android emulator and sends real files to it.

usage: python device_test.py Flick.apk flick-for-this-computer log-folder
"""
import hashlib, json, os, re, subprocess, sys, time, urllib.request

apk, flick, logs = map(os.path.abspath, sys.argv[1:4])
API = subprocess.run(['adb', 'shell', 'getprop', 'ro.build.version.sdk'], capture_output=True, text=True).stdout.strip()
PKG = 'com.malzu.flick'
W = '/tmp/flick-android'
failed = []
os.makedirs(W + '/src', exist_ok=True)


def adb(*a, **k):
    return subprocess.run(['adb', *a], capture_output=True, text=True, timeout=k.get('timeout', 120)).stdout


def check(name, ok, extra=''):
    print(('PASS  ' if ok else 'FAIL  ') + name, extra, flush=True)
    if not ok:
        failed.append(name)


PC = 'pc1'


def start_pc(port):
    p = subprocess.Popen([flick, '-data', W + '/' + PC, '-download', W + '/received', '-name', 'Test ' + PC, '-port', str(port), '-no-window'], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    time.sleep(3)
    return p


def call(path, body=None):
    i = json.load(open(W + '/' + PC + '/instance.json'))
    r = urllib.request.Request(i['url'] + 'ui/' + path, data=None if body is None else json.dumps(body).encode(), method='GET' if body is None else 'POST')
    r.add_header('X-Flick-Token', i['token'])
    r.add_header('Content-Type', 'application/json')
    return json.loads(urllib.request.urlopen(r, timeout=30).read())


def screen():
    """Text on the phone's screen, with positions."""
    adb('shell', 'uiautomator', 'dump', '/sdcard/ui.xml')
    x = adb('shell', 'cat', '/sdcard/ui.xml')
    out = []
    for n in re.findall(r'<node [^>]*>', x):
        t = re.search(r' text="([^"]*)"', n).group(1) or re.search(r' content-desc="([^"]*)"', n).group(1)
        b = list(map(int, re.findall(r'\d+', re.search(r'bounds="([^"]*)"', n).group(1))))
        if t:
            out.append((t, (b[0] + b[2]) // 2, (b[1] + b[3]) // 2))
    return out


def find(text, secs=60, exact=False):
    end = time.time() + secs
    while time.time() < end:
        now = screen()
        if any("isn't responding" in t or 'isn&apos;t responding' in t for t, _, _ in now):
            print('info  emulator:', [t for t, _, _ in now][:4], flush=True)
            for t, x, y in now:
                if t == 'Wait':
                    adb('shell', 'input', 'tap', str(x), str(y))
            time.sleep(2)
            continue
        for t, x, y in now:
            if t == text or (not exact and text in t):
                return x, y
        time.sleep(1)
    return None


def tap(text, secs=60, exact=True):
    p = find(text, secs, exact)
    if p:
        adb('shell', 'input', 'tap', str(p[0]), str(p[1]))
    return bool(p)


def shot(name):
    with open('%s/android%s-%s.png' % (logs, API, name), 'wb') as f:
        f.write(subprocess.run(['adb', 'exec-out', 'screencap', '-p'], capture_output=True).stdout)


def tree(root):
    return {os.path.relpath(os.path.join(a, f), root): hashlib.sha256(open(os.path.join(a, f), 'rb').read()).hexdigest() for a, _, fs in os.walk(root) for f in fs}


def wait(tid, secs=180):
    end = time.time() + secs
    while time.time() < end:
        t = [t for t in call('state')['transfers'] if t['id'] == tid][0]
        if t['state'] in ('done', 'failed', 'cancelled', 'declined'):
            break
        time.sleep(0.5)
    return t


print('Android API', API, adb('shell', 'getprop', 'ro.build.version.release').strip())
with open(W + '/src/video.mp4', 'wb') as f:
    f.write(os.urandom(60_000_000))
d = W + '/src/صور السيارات'
for i in range(60):
    os.makedirs('%s/set%d' % (d, i % 3), exist_ok=True)
    open('%s/set%d/car %d.jpg' % (d, i % 3, i), 'wb').write(os.urandom(i * 997))

adb('shell', 'settings', 'put', 'global', 'hide_error_dialogs', '1')
r = adb('install', '-r', '-g', apk, timeout=300)
check('installs', 'Success' in r, r.strip())
adb('logcat', '-c')
adb('shell', 'am', 'start', '-W', '-n', PKG + '/app.flick.MainActivity')
check('opens and shows the interface', bool(find('Nearby', 90)))
time.sleep(2)
shot('1-start')

# 1. the phone finds a computer by itself and sends to it
# (the emulator's network can reach this computer, but not the other way round)
pc = start_pc(48555)
tap('Look for devices again', 20)
check('finds a nearby computer by itself', bool(find('Test pc1', 60)))
shot('2-found')


def accept_on_pc():
    for _ in range(80):
        for q in call('state')['requests'] or []:
            call('request/accept', {'id': q['id'], 'trust': True})
            return True
        time.sleep(0.5)
    return False


def incoming(n):
    for _ in range(120):
        got = [t for t in call('state')['transfers'] if t['dir'] == 'in' and t['state'] == 'done']
        if len(got) >= n:
            return got[0]
        time.sleep(0.5)


adb('shell', "am start -n %s/app.flick.MainActivity -a android.intent.action.SEND -t text/plain --es android.intent.extra.TEXT 'hello from another app'" % PKG)
check('share text from another app', bool(find('hello from another app', 40)))
tap('Test pc1', 20, exact=False)
accept_on_pc()
t = incoming(1)
check('message arrives on the computer', bool(t) and t.get('text') == 'hello from another app', t and t.get('text'))

# a file shared from another app (the way Android's own Files app shares it)
photo = os.urandom(8_000_000)
open(W + '/photo.jpg', 'wb').write(photo)
adb('push', W + '/photo.jpg', '/sdcard/Download/holiday photo.jpg')
uri = 'content://com.android.externalstorage.documents/document/primary%3ADownload%2Fholiday%20photo.jpg'
r = subprocess.run(['adb', 'shell', "am start -n %s/app.flick.MainActivity -a android.intent.action.SEND -d '%s' -t image/jpeg --eu android.intent.extra.STREAM '%s' --grant-read-uri-permission" % (PKG, uri, uri)], capture_output=True, text=True)
check('share a photo from another app', bool(find('holiday photo.jpg', 40)), (r.stdout + r.stderr)[-300:])
shot('3-photo')
tap('Test pc1', 20, exact=False)
t = incoming(2)
f = W + '/received/holiday photo.jpg'
check('photo arrives identical', bool(t) and os.path.exists(f) and open(f, 'rb').read() == photo, t and t.get('error'))

# the Files button and Android's file picker
adb('push', W + '/photo.jpg', '/sdcard/Download/contract.jpg')
adb('shell', 'content call --method scan_volume --uri content://media --arg external_primary')
tap('Send', 20)
tap('Files', 20)
ok = tap('contract.jpg', 40)
if not ok:
    print('info  picker shows:', [t for t, _, _ in screen()][:40])
shot('3-picker')
check('pick a file with the Files button', ok and bool(find('Now tap a device to send.', 30)))
tap('Test pc1', 20, exact=False)
t = incoming(3)
f = W + '/received/contract.jpg'
check('picked file arrives identical', bool(t) and os.path.exists(f) and open(f, 'rb').read() == photo, t and t.get('error'))
call('quit', {})
pc.wait(15)

# 2. a computer sends to the phone
PC = 'pc2'
pc = start_pc(48600)
adb('forward', 'tcp:48555', 'tcp:48555')
info = call('peer/add', {'address': '127.0.0.1:48555'})
check('a computer can reach the phone', info.get('platform') == 'android', info.get('name'))
adb('shell', 'am', 'start', '-n', PKG + '/app.flick.MainActivity')

# a video and a folder, approved on the phone
tid = call('send', {'targets': [info['id']], 'sources': [{'kind': 'path', 'ref': W + '/src/video.mp4'}, {'kind': 'path', 'ref': d, 'dir': True}]})['ids'][0]
check('asks before receiving', bool(find('wants to send you', 40)))
shot('4-request')
tap('Always accept from Test pc2', 20, exact=False)
time.sleep(1)
tap('Accept', 20)
t = wait(tid)
check('receives files', t['state'] == 'done', '%s %s' % (t['state'], t.get('error', '')))
time.sleep(2)
shot('5-received')
subprocess.run(['adb', 'pull', '/sdcard/Download/Flick', W + '/pulled'], capture_output=True)
got = {k: v for k, v in tree(W + '/pulled').items() if '.flick-partial' not in k}
check('every byte identical, in Download/Flick', got == tree(W + '/src'), '%d files' % len(got))

# 3. in the background
adb('shell', 'input', 'keyevent', 'HOME')
time.sleep(5)
open(W + '/later.bin', 'wb').write(os.urandom(5_000_000))
t = wait(call('send', {'targets': [info['id']], 'sources': [{'kind': 'path', 'ref': W + '/later.bin'}]})['ids'][0], 60)
check('receives in the background from a trusted device', t['state'] == 'done', '%s %s' % (t['state'], t.get('error', '')))

crash = [l for l in adb('logcat', '-d').splitlines() if 'Process: ' + PKG in l or ('Fatal signal' in l and 'flick' in l)]
check('no crashes', not crash, crash[:3])
pc.terminate()
print('RESULT:', 'all passed' if not failed else 'FAILED: ' + ', '.join(failed))
if failed:
    print('\n'.join(l for l in adb('logcat', '-d').splitlines() if re.search(r'flick|AndroidRuntime:|chromium', l, re.I) and 'NodeInfoDumper' not in l and 'WindowManager' not in l)[-6000:])
    print('screen:', [t for t, _, _ in screen()][:60])
sys.exit(1 if failed else 0)
