#!/usr/bin/env python3
"""Regression checks against a running Icecast binary.

usage: regression.py <icecast binary> <template config> [port]

1. CVE-2026-132177: stale inline_url in format_mp3.c (run with an ASan build to see the read).
2. Config reload after /admin/listclients must not deadlock the server.
3. Guessing the admin password is slowed down, except from this machine itself.
"""
import base64, os, re, shutil, socket, subprocess, sys, tempfile, time, urllib.error, urllib.parse, urllib.request

binary, template = sys.argv[1:3]
port = int(sys.argv[3]) if len(sys.argv) > 3 else 18123
AUTH = "Basic " + base64.b64encode(b"admin:testpw").decode()


def request(path, method="GET", timeout=5):
    r = urllib.request.Request(f"http://127.0.0.1:{port}{path}", method=method, headers={"Authorization": AUTH})
    return urllib.request.urlopen(r, timeout=timeout).read().decode()


def source():
    s = socket.create_connection(("127.0.0.1", port))
    cred = base64.b64encode(b"source:testpw").decode()
    s.sendall(f"SOURCE /t.mp3 HTTP/1.0\r\nAuthorization: Basic {cred}\r\nContent-Type: audio/mpeg\r\nicy-metaint: 1024\r\n\r\n".encode())
    s.recv(500)
    return s


def block(meta=""):
    m = meta.encode()
    n = (len(m) + 15) // 16
    return b"\xff\xfb\x90\x64" * 256 + bytes([n]) + m.ljust(n * 16, b"\0")


def login(ip, password):
    h = {"Authorization": "Basic " + base64.b64encode(f"admin:{password}".encode()).decode()}
    try:
        return urllib.request.urlopen(urllib.request.Request(f"http://{ip}:{port}/admin/stats", headers=h), timeout=5).status
    except urllib.error.HTTPError as e:
        return e.code


def check_brake(failed):
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as s:  # sends nothing, only finds our own address
        try:
            s.connect(("192.0.2.1", 9))
            ip = s.getsockname()[0]
        except OSError:
            return print("no network address, skipped the password brake")
    for _ in range(9):
        login(ip, "wrong")
    if login(ip, "testpw") != 200:
        failed.append("a few wrong passwords already block the right one")
    for _ in range(15):
        login(ip, "wrong")
        login("127.0.0.1", "wrong")
    if login(ip, "testpw") != 401:
        failed.append("password guessing is not slowed down")
    if login("127.0.0.1", "testpw") != 200:
        failed.append("the panel is slowed down")
    time.sleep(13)
    if login(ip, "testpw") != 200:
        failed.append("the password brake does not let go")


def main():
    d = tempfile.mkdtemp()
    cfg = open(template).read()
    cfg = re.sub(r"<port>\d+</port>", f"<port>{port}</port>", cfg, count=1)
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
    failed = []
    try:
        time.sleep(1.5)
        s = source()
        listener = socket.create_connection(("127.0.0.1", port))
        listener.sendall(b"GET /t.mp3 HTTP/1.0\r\nIcy-MetaData: 1\r\n\r\n")
        s.sendall(block("StreamTitle='first';StreamUrl='http://example.org/x';") + block() * 40)
        time.sleep(0.6)
        got = b""
        for i in range(6):
            song = urllib.parse.quote(f"title {i} " + "y" * 60)
            request(f"/admin/metadata?mount=/t.mp3&mode=updinfo&song={song}", "POST")
            s.sendall(block() * 40)
            time.sleep(0.25)
        listener.settimeout(1)
        try:
            while chunk := listener.recv(65536):
                got += chunk
        except TimeoutError:
            pass
        urls = set(re.findall(rb"title [45][^\0]*?';(StreamUrl='[^\0]*)", got))
        if urls != {b"StreamUrl='http://example.org/x';"}:
            failed.append(f"metadata sent to listeners is wrong: {urls}")
        request("/admin/listclients?mount=/t.mp3")
        request("/admin/reloadconfig", "POST")
        time.sleep(1.5)
        request("/status.xsl")
        check_brake(failed)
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
