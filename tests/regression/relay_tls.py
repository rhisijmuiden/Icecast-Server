#!/usr/bin/env python3
"""Checks relays from https:// addresses. Needs the openssl command.

usage: relay_tls.py <icecast binary> <template config> [port]
"""
import base64, os, pwd, re, socket, ssl, subprocess, sys, tempfile, threading, time, urllib.request

binary, template = sys.argv[1:3]
port = int(sys.argv[3]) if len(sys.argv) > 3 else 18223
GOOD, WRONG_HOST, UNKNOWN_CA, PLAIN = port + 1, port + 2, port + 3, port + 4
LOGIN = "Basic " + base64.b64encode(b"relay:s3cret").decode()
seen = {}  # path -> list of Authorization headers


def certificates(d):
    def run(*a):
        subprocess.run(["openssl", *a], check=True, cwd=d, capture_output=True)
    for ca in ("ca", "otherca"):
        run("req", "-x509", "-newkey", "rsa:2048", "-nodes", "-keyout", ca + ".key", "-out", ca + ".pem", "-subj", "/CN=" + ca, "-days", "2")
    for name, ca, san in (("good", "ca", "DNS:localhost"), ("wronghost", "ca", "DNS:wrong.example"), ("unknown", "otherca", "DNS:localhost")):
        with open(f"{d}/{name}.ext", "w") as f:
            f.write("subjectAltName=" + san)
        run("req", "-newkey", "rsa:2048", "-nodes", "-keyout", name + ".key", "-out", name + ".csr", "-subj", "/CN=" + name)
        run("x509", "-req", "-in", name + ".csr", "-CA", ca + ".pem", "-CAkey", ca + ".key", "-CAcreateserial", "-days", "2", "-out", name + ".pem", "-extfile", name + ".ext")


def handle(raw, ctx):
    try:
        s = ctx.wrap_socket(raw, server_side=True) if ctx else raw
        req = b""
        while b"\r\n\r\n" not in req:
            data = s.recv(4096)
            if not data:
                return
            req += data
        path = req.split()[1].decode()
        auth = re.search(rb"Authorization: (.*)\r\n", req)
        seen.setdefault(path, []).append(auth and auth[1].decode())
        if path == "/moved":  # http -> https, like a normal web server does
            s.sendall(f"HTTP/1.1 301 Moved\r\nLocation: https://localhost:{GOOD}/live\r\n\r\n".encode())
        elif path == "/down":  # https -> http must lose the login
            s.sendall(f"HTTP/1.1 302 Found\r\nLocation: http://localhost:{PLAIN}/plain\r\n\r\n".encode())
        elif path == "/private" and (not auth or auth[1].decode() != LOGIN):
            s.sendall(b"HTTP/1.0 401 Unauthorized\r\n\r\n")
        else:
            s.sendall(b"HTTP/1.0 200 OK\r\nContent-Type: audio/mpeg\r\n\r\n")
            while True:
                s.sendall(b"\xff\xfb\x90\x64" * 4096)  # one full TLS record of 16 KiB
                time.sleep(0.25)
        s.close()
    except OSError:
        pass


def serve(p, ctx=None):
    l = socket.create_server(("127.0.0.1", p))

    def loop():
        while True:
            threading.Thread(target=handle, args=(l.accept()[0], ctx), daemon=True).start()
    threading.Thread(target=loop, daemon=True).start()


def main():
    d = tempfile.mkdtemp()
    os.chmod(d, 0o755)
    certificates(d)
    for p, name in ((GOOD, "good"), (WRONG_HOST, "wronghost"), (UNKNOWN_CA, "unknown")):
        ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        ctx.load_cert_chain(f"{d}/{name}.pem", f"{d}/{name}.key")
        serve(p, ctx)
    serve(PLAIN)

    relays = {
        "/ok": f"https://localhost:{GOOD}/live", "/private": f"https://localhost:{GOOD}/private",
        "/moved": f"http://localhost:{PLAIN}/moved", "/down": f"https://localhost:{GOOD}/down",
        "/plain": f"http://localhost:{PLAIN}/live",
        "/wronghost": f"https://localhost:{WRONG_HOST}/x", "/unknown": f"https://localhost:{UNKNOWN_CA}/x",
        "/notls": f"https://localhost:{PLAIN}/x",
    }
    want_up = {"/ok", "/private", "/moved", "/down", "/plain"}
    xml = "".join(f"<relay><local-mount>{m}</local-mount><on-demand>0</on-demand><upstream type=\"normal\"><uri>{u}</uri>"
                  "<username>relay</username><password>s3cret</password></upstream></relay>" for m, u in relays.items())
    cfg = open(template).read()
    cfg = re.sub(r"<port>\d+</port>", f"<port>{port}</port>", cfg, count=1)
    cfg = re.sub(r"<logdir>.*?</logdir>", f"<logdir>{d}</logdir>", cfg)
    root = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
    cfg = re.sub(r"<webroot>.*?</webroot>", f"<webroot>{root}/web</webroot>", cfg)
    cfg = re.sub(r"<adminroot>.*?</adminroot>", f"<adminroot>{root}/admin</adminroot>", cfg)
    cfg = re.sub(r"<sources>\d+</sources>", "<sources>20</sources>", cfg)
    cfg = cfg.replace("</icecast>", xml + "</icecast>")
    path = f"{d}/icecast.xml"
    with open(path, "w") as f:
        f.write(cfg)
    kw = {}
    if os.getuid() == 0:
        u = pwd.getpwnam("nobody")
        for p in (d, path):
            os.chown(p, u.pw_uid, u.pw_gid)
        kw = dict(user=u.pw_uid, group=u.pw_gid, extra_groups=[])
    err = open(f"{d}/stderr", "w")
    p = subprocess.Popen([binary, "-c", path], stdout=err, stderr=err, env={"SSL_CERT_FILE": f"{d}/ca.pem"}, **kw)
    failed = []
    try:
        time.sleep(6)
        for m in relays:
            try:
                r = urllib.request.urlopen(f"http://127.0.0.1:{port}{m}", timeout=5)
                data = r.read(200000)
                up = len(data) == 200000 and data[:4] == b"\xff\xfb\x90\x64"
            except OSError:
                up = False
            if up != (m in want_up):
                failed.append(f"{m}: {'up' if up else 'down'}")
        if seen.get("/private", [None])[0] != LOGIN:
            failed.append(f"login over TLS was {seen.get('/private')}")
        if any(seen.get("/plain", ["none"])):
            failed.append("login leaked by a redirect from https to http")
        if p.poll() is not None:
            failed.append("server stopped")
    finally:
        if p.poll() is None:
            p.terminate()
        try:
            started = time.time()
            p.wait(10)
            print(f"stopped in {time.time() - started:.1f} s")
        except subprocess.TimeoutExpired:
            failed.append("server did not stop")
            p.kill()
    text = open(f"{d}/stderr").read()
    if "AddressSanitizer" in text:
        failed.append(text[:3000])
    if failed:
        print("FAILED:", *failed, sep="\n  ")
        print("log:", d)
        return 1
    print("ok")
    return 0


sys.exit(main())
