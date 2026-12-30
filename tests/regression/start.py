#!/usr/bin/env python3
"""Checks where a new listener starts in a running stream.

usage: start.py <icecast binary> <template config> [port]

A browser that gets the stream from the middle of an MP3 or AAC frame first collects
128 KiB before it plays, so a new listener has to start on the first byte of a frame.
"""
import base64, os, random, re, shutil, socket, subprocess, sys, tempfile, time
from concurrent.futures import ThreadPoolExecutor

binary, template = sys.argv[1:3]
port = int(sys.argv[3]) if len(sys.argv) > 3 else 18126
failed = []
rnd = random.Random(1)


def mp3(kbps, index):
    """Frames at 44100 Hz. The padding differs, as in a real stream, and the noise holds false frame starts."""
    out = []
    for i in range(300):
        pad = i % 3 == 0
        size = 144000 * kbps // 44100 + pad
        body = bytearray(rnd.randbytes(size - 4))
        body[50:54] = b"\xff\xfb\x90\x64"
        out.append(bytes([0xFF, 0xFB, index << 4 | pad << 1, 0x64]) + body)
    return out


def aac():
    out = []
    for _ in range(400):
        size = rnd.randrange(200, 700)
        out.append(bytes([0xFF, 0xF1, 0x50, 0x80 | size >> 11, size >> 3 & 0xFF, (size & 7) << 5 | 0x1F, 0xFC]) + rnd.randbytes(size - 7))
    return out


def source(mount, kind, data, metaint=0):
    s = socket.create_connection(("127.0.0.1", port))
    cred = base64.b64encode(b"source:testpw").decode()
    meta = f"icy-metaint: {metaint}\r\n" if metaint else ""
    s.sendall(f"SOURCE {mount} HTTP/1.0\r\nAuthorization: Basic {cred}\r\nContent-Type: {kind}\r\n{meta}\r\n".encode())
    s.recv(500)
    if metaint:
        data = b"".join(data[i:i + metaint] + b"\0" * (len(data[i:i + metaint]) == metaint) for i in range(0, len(data), metaint))
    s.sendall(data)
    time.sleep(0.5)
    return s


def listen(mount, extra=""):
    s = socket.create_connection(("127.0.0.1", port))
    s.sendall(f"GET {mount} HTTP/1.0\r\n{extra}\r\n".encode())
    s.settimeout(0.7)
    got = b""
    try:
        while chunk := s.recv(65536):
            got += chunk
    except TimeoutError:
        pass
    s.close()
    return got.partition(b"\r\n\r\n")[2]


def check(name, kind, frames, metaint=0):
    data = b"".join(frames)
    starts, at = set(), 0
    for f in frames:
        starts.add(at)
        at += len(f)
    def one(cut):
        mount = f"/{name}-{cut}"
        sent = data[:len(data) - cut]
        s = source(mount, kind, sent, metaint)
        got = listen(mount)
        where = sent.find(got[:64]) if len(got) > 20000 else -1
        if where not in starts:
            failed.append(f"{mount} starts at byte {where}, not on a frame ({len(got)} bytes)")
        elif where < 1400:
            failed.append(f"{mount} did not start in the middle of the stream, this test proves nothing")
        elif not sent.startswith(got, where):
            failed.append(f"{mount} is damaged")
        if not metaint and cut == 0:
            icy = listen(mount, "Icy-MetaData: 1\r\n")
            if sent.find(icy[:16000]) not in starts or icy[16000:16017] != b"\1StreamTitle='';\0":
                failed.append(f"{mount} has its titles in the wrong place")
        s.close()

    # Another length before each listener, so the burst starts somewhere else every time.
    with ThreadPoolExecutor() as pool:
        list(pool.map(one, (0, 1400, 2800, 4200)))


def checks():
    check("mp3-128", "audio/mpeg", mp3(128, 9))
    check("mp3-320", "audio/mpeg", mp3(320, 14))
    check("mp3-inline", "audio/mpeg", mp3(128, 9), 1024)
    check("aac", "audio/aac", aac())
    # Not something with frames we know: it has to arrive as before.
    noise = rnd.randbytes(100000)
    s = source("/noise", "audio/mpeg", noise)
    if len(got := listen("/noise")) < 60000 or got not in noise:
        failed.append("a stream without known frames does not arrive")
    s.close()


def main():
    d = tempfile.mkdtemp()
    cfg = open(template).read()
    cfg = re.sub(r"<port>\d+</port>", f"<port>{port}</port>", cfg, count=1)
    cfg = re.sub(r"<sources>\d+</sources>", "<sources>50</sources>", cfg)
    cfg = re.sub(r"<logdir>.*?</logdir>", f"<logdir>{d}</logdir>", cfg)
    root = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
    cfg = re.sub(r"<webroot>.*?</webroot>", f"<webroot>{root}/web</webroot>", cfg)
    cfg = re.sub(r"<adminroot>.*?</adminroot>", f"<adminroot>{root}/admin</adminroot>", cfg)
    cfg = re.sub(r"<(source|admin)-password>.*?<", r"<\1-password>testpw<", cfg)
    path = os.path.join(d, "icecast.xml")
    with open(path, "w") as f:
        f.write(cfg)
    kw = {}
    if os.getuid() == 0:
        import pwd
        u = pwd.getpwnam("nobody")
        for p in (d, path):
            os.chown(p, u.pw_uid, u.pw_gid)
        kw = dict(user=u.pw_uid, group=u.pw_gid, extra_groups=[])
    os.chmod(path, 0o600)
    err = open(os.path.join(d, "stderr"), "w")
    p = subprocess.Popen([binary, "-c", path], stdout=err, stderr=err, env={"ASAN_OPTIONS": "detect_leaks=0"}, **kw)
    try:
        time.sleep(1.5)
        checks()
    except Exception as e:
        failed.append(f"server stopped answering: {e!r}")
    asan = "AddressSanitizer" in open(err.name).read()
    if asan or p.poll() is not None:
        failed.append("server crashed" + (" (AddressSanitizer report)" if asan else ""))
        print("\n".join(open(err.name).read().splitlines()[:12]))
    p.kill()
    shutil.rmtree(d)
    print("FAILED: " + "; ".join(failed) if failed else "ok")
    sys.exit(bool(failed))


main()
