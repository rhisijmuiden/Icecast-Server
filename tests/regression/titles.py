#!/usr/bin/env python3
"""Checks the title history of a running Icecast binary, as the listener page reads it.

usage: titles.py <icecast binary> <template config> [port]

Oldest first with a start time, no repeats, ten titles at most, readable in every
encoding, and no crash when titles change or sources leave while others read them.
"""
import base64, html, json, os, re, shutil, socket, subprocess, sys, tempfile, threading, time, urllib.parse, urllib.request

binary, template = sys.argv[1:3]
port = int(sys.argv[3]) if len(sys.argv) > 3 else 18124
AUTH = "Basic " + base64.b64encode(b"admin:testpw").decode()
failed = []


def request(path, method="GET"):
    r = urllib.request.Request(f"http://127.0.0.1:{port}{path}", method=method, headers={"Authorization": AUTH})
    return urllib.request.urlopen(r, timeout=5).read()


def source(mount, inline):
    s = socket.create_connection(("127.0.0.1", port))
    cred = base64.b64encode(b"source:testpw").decode()
    meta = "icy-metaint: 1024\r\n" if inline else ""
    s.sendall(f"SOURCE {mount} HTTP/1.0\r\nAuthorization: Basic {cred}\r\nContent-Type: audio/mpeg\r\n{meta}\r\n".encode())
    s.recv(500)
    return s


def block(title=None):
    m = b"" if title is None else b"StreamTitle='" + title + b"';"
    n = (len(m) + 15) // 16
    return b"\xff\xfb\x90\x64" * 256 + bytes([n]) + m.ljust(n * 16, b"\0")


def tracks(mount):
    return json.loads(request("/admin/publicstats.json"))[1]["source"][mount]["playlist"]["playlist"]["track"]


def expect(what, got, want):
    if got != want:
        failed.append(f"{what}: {got!r} instead of {want!r}")


def checks():
    begin = int(time.time())
    s = source("/inline.mp3", True)
    for title in ("One", "Caf\u00e9 utf8".encode(), "Caf\u00e9 latin".encode("latin-1"), "Caf\u00e9 latin".encode("latin-1") + b" "):
        s.sendall(block(title if isinstance(title, bytes) else title.encode()) + block() * 8)
        time.sleep(0.4)
    got = tracks("/inline.mp3")
    expect("inline titles", [t.get("title") for t in got], ["One", "Caf\u00e9 utf8", "Caf\u00e9 latin", "Caf\u00e9 latin "])
    for t in got:
        if not begin <= t.get("started", 0) <= time.time() + 1:
            failed.append(f"no start time: {t}")
            break
    shown = re.findall(r"<display-title>(.*?)</display-title>", html.unescape(request("/admin/stats?mount=/inline.mp3").decode()))
    expect("title in the statistics", shown, ["Caf\u00e9 latin "])

    s = source("/sent.mp3", False)
    s.sendall(block() * 8)
    time.sleep(0.4)
    for title in ["A \u0142", "A \u0142"] + [f"T{i}" for i in range(12)]:
        q = urllib.parse.urlencode({"mount": "/sent.mp3", "mode": "updinfo", "charset": "UTF-8", "song": title})
        request("/admin/metadata?" + q, "POST")
        s.sendall(block() * 8)
        time.sleep(0.15)
        if title == "T0":
            expect("sent titles", [t.get("title") for t in tracks("/sent.mp3") if t.get("title")], ["A \u0142", "T0"])
    expect("last ten titles", [t.get("title") for t in tracks("/sent.mp3")], [f"T{i}" for i in range(2, 12)])

    # Readers and a source that changes its title all the time.
    end = time.time() + 5
    def read():
        while time.time() < end:
            try:
                request("/admin/publicstats.json")
            except OSError as e:
                return failed.append(f"reading failed: {e!r}")
    def rename():
        n = 0
        while time.time() < end:
            n += 1
            try:
                request(f"/admin/metadata?mount=/busy.mp3&mode=updinfo&song=Sent%20{n}", "POST")
            except OSError:
                pass  # refused before the source is there; a crash shows below
    readers = [threading.Thread(target=read) for _ in range(8)] + [threading.Thread(target=rename) for _ in range(2)]
    [r.start() for r in readers]
    s = source("/busy.mp3", True)
    i = 0
    while time.time() < end:
        s.sendall(b"".join(block(b"Busy %d" % (i + k)) for k in range(50)))
        i += 50
        time.sleep(0.005)
    [r.join() for r in readers]
    s.close()

    # Sources that come and go, while visitors without a password read.
    end = time.time() + 12
    def visit(path):
        while time.time() < end:
            try:
                urllib.request.urlopen(f"http://127.0.0.1:{port}{path}", timeout=5).read()
            except OSError as e:
                return failed.append(f"reading {path} while a source leaves failed: {e!r}")
    def come_and_go(mount):
        while time.time() < end:
            try:
                with source(mount, True) as c:
                    for k in range(100):
                        c.sendall(block(b"Song %d" % k))
            except OSError:
                pass  # the previous connection still holds the mount
            time.sleep(0.05)
    def update(mount):
        while time.time() < end:
            try:
                request(f"/admin/metadata?mount={mount}&mode=updinfo&song=Sent", "POST")
            except OSError:
                pass
    mounts = [f"/gone{n}.mp3" for n in range(3)]
    threads = [threading.Thread(target=visit, args=(p,)) for p in ("/status.xsl", "/admin/publicstats.json") * 3]
    threads += [threading.Thread(target=f, args=(m,)) for m in mounts for f in (come_and_go, update)]
    [x.start() for x in threads]
    [x.join() for x in threads]
    request("/status.xsl")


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
    try:
        time.sleep(1.5)
        checks()
    except Exception as e:
        failed.append(f"server stopped answering: {e!r}")
    asan = "AddressSanitizer" in open(err.name).read()
    if asan or p.poll() is not None:
        failed.append("server crashed" + (" (AddressSanitizer report)" if asan else ""))
        print("\n".join(open(err.name).read().splitlines()[:60]))
    p.kill()
    shutil.rmtree(d)
    print("FAILED: " + "; ".join(failed) if failed else "ok")
    sys.exit(bool(failed))


main()
