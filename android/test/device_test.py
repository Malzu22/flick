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


def call(path, body=None):
    i = json.load(open(W + '/pc/instance.json'))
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
        for t, x, y in screen():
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

r = adb('install', '-r', '-g', apk, timeout=300)
check('installs', 'Success' in r, r.strip())
adb('logcat', '-c')
adb('shell', 'am', 'start', '-W', '-n', PKG + '/app.flick.MainActivity')
check('opens and shows the interface', bool(find('Nearby', 90)))
time.sleep(2)
shot('1-start')

pc = subprocess.Popen([flick, '-data', W + '/pc', '-download', W + '/received', '-name', 'Test PC', '-port', '48600', '-no-window'], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
time.sleep(3)
adb('forward', 'tcp:48700', 'tcp:48555')
info = call('peer/add', {'address': '127.0.0.1:48700'})
check('another device can reach it', info.get('platform') == 'android', info.get('name'))

# 1. a video and a folder, approved on the phone
tid = call('send', {'targets': [info['id']], 'sources': [{'kind': 'path', 'ref': W + '/src/video.mp4'}, {'kind': 'path', 'ref': d, 'dir': True}]})['ids'][0]
check('asks before receiving', bool(find('wants to send you', 40)))
shot('2-request')
tap('Always accept from Test PC', 20, exact=False)
time.sleep(1)
tap('Accept', 20)
t = wait(tid)
check('receives files', t['state'] == 'done', '%s %s' % (t['state'], t.get('error', '')))
time.sleep(2)
shot('3-received')
subprocess.run(['adb', 'pull', '/sdcard/Download/Flick', W + '/pulled'], capture_output=True)
got = {k: v for k, v in tree(W + '/pulled').items() if '.flick-partial' not in k}
check('every byte identical, in Download/Flick', got == tree(W + '/src'), '%d files' % len(got))

# 2. in the background
adb('shell', 'input', 'keyevent', 'HOME')
time.sleep(5)
open(W + '/later.bin', 'wb').write(os.urandom(5_000_000))
t = wait(call('send', {'targets': [info['id']], 'sources': [{'kind': 'path', 'ref': W + '/later.bin'}]})['ids'][0], 60)
check('receives in the background from a trusted device', t['state'] == 'done', '%s %s' % (t['state'], t.get('error', '')))

# 3. Share -> Flick
adb('shell', "am start -n %s/app.flick.MainActivity -a android.intent.action.SEND -t text/plain --es android.intent.extra.TEXT 'hello from another app'" % PKG)
check('share from another app', bool(find('hello from another app', 40)))
shot('4-share')

crash = [l for l in adb('logcat', '-d').splitlines() if 'FATAL EXCEPTION' in l or ('Fatal signal' in l and 'flick' in l)]
check('no crashes', not crash, crash[:3])
pc.terminate()
print('RESULT:', 'all passed' if not failed else 'FAILED: ' + ', '.join(failed))
if failed:
    print('\n'.join(l for l in adb('logcat', '-d').splitlines() if re.search(r'flick|AndroidRuntime|chromium', l, re.I))[-6000:])
    print('screen:', [t for t, _, _ in screen()][:60])
sys.exit(1 if failed else 0)
