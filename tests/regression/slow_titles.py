#!/usr/bin/env python3
"""Checks that listeners who read slowly get whole titles from a running Icecast binary.

usage: slow_titles.py <icecast binary> <template config> [port]

A title block that was sent half has to be finished with its own other half: also when the
title has changed since, and when the listener was moved to another source. A listener who ends up
at another kind of stream is dropped, and nothing else.
"""
import base64, concurrent.futures, functools, os, re, shutil, socket, ssl, struct, subprocess, sys, tempfile, time, urllib.parse, urllib.request

binary, template = sys.argv[1:3]
port = int(sys.argv[3]) if len(sys.argv) > 3 else 18126
AUTH = "Basic " + base64.b64encode(b"admin:testpw").decode()
INTERVAL = 1400  # one buffer inside Icecast, so a title block falls between two buffers
AUDIO = b"\x55"
LISTENERS = 60
MOUNTS = f"""
    <mount type="normal"><mount-name>/change.mp3</mount-name><mp3-metadata-interval>{INTERVAL}</mp3-metadata-interval></mount>
    <mount type="normal"><mount-name>/first.mp3</mount-name><mp3-metadata-interval>{INTERVAL}</mp3-metadata-interval>
        <fallback-mount>/second.mp3</fallback-mount></mount>
    <mount type="normal"><mount-name>/second.mp3</mount-name><mp3-metadata-interval>{INTERVAL}</mp3-metadata-interval></mount>
    <mount type="normal"><mount-name>/first.ogg</mount-name><fallback-mount>/second.ogg</fallback-mount></mount>
    <mount type="normal"><mount-name>/kind.ogg</mount-name><fallback-mount>/idle</fallback-mount></mount>
    <mount type="normal"><mount-name>/kind.txt</mount-name><fallback-mount>/kind.webm</fallback-mount></mount>
    <relay><local-mount>/idle</local-mount><on-demand>1</on-demand>
        <upstream type="normal"><uri>http://127.0.0.1:{port}/change.mp3</uri></upstream></relay>
"""
failed = []


@functools.lru_cache(None)
def crc(data):
    r = 0
    for byte in data:
        r = (r << 8 & 0xffffffff) ^ CRC[r >> 24 ^ byte]
    return r


CRC = []
for i in range(256):
    r = i << 24
    for _ in range(8):
        r = (r << 1 ^ (0x04c11db7 if r >> 31 else 0)) & 0xffffffff
    CRC.append(r)


def ogg_page(serial, number, packet, flags=0):
    lacing = bytes([255] * (len(packet) // 255) + [len(packet) % 255])
    page = struct.pack("<4sBBqIIIB", b"OggS", 0, flags, number * 960, serial, number, 0, len(lacing)) + lacing + packet
    return page[:22] + struct.pack("<I", crc(page)) + page[26:]


def opus_headers(serial, title):
    head = b"OpusHead" + struct.pack("<BBHIHB", 1, 2, 0, 48000, 0, 0)
    tag = b"TITLE=" + title
    tags = b"OpusTags" + struct.pack("<I", 4) + b"test" + struct.pack("<II", 1, len(tag)) + tag
    return ogg_page(serial, 0, head, 2) + ogg_page(serial, 1, tags)


def ogg_audio(serial, first, count):
    return b"".join(ogg_page(serial, first + n, b"\x55" * 1000) for n in range(count))


def source(mount, kind="audio/mpeg"):
    s = socket.create_connection(("127.0.0.1", port))
    cred = base64.b64encode(b"source:testpw").decode()
    s.sendall(f"SOURCE {mount} HTTP/1.0\r\nAuthorization: Basic {cred}\r\nContent-Type: {kind}\r\n\r\n".encode())
    s.recv(500)
    return s


def set_title(mount, title):
    q = urllib.parse.urlencode({"mount": mount, "mode": "updinfo", "charset": "UTF-8", "song": title})
    r = urllib.request.Request(f"http://127.0.0.1:{port}/admin/metadata?{q}", method="POST", headers={"Authorization": AUTH})
    urllib.request.urlopen(r, timeout=5).read()


def long_title(n):
    return f"Long {n} ".ljust(3000 + n % 7 * 100, "x")


def listen(mount, tls=False):
    s = socket.socket()
    s.setsockopt(socket.SOL_SOCKET, socket.SO_RCVBUF, 4096)
    s.settimeout(5)
    s.connect(("127.0.0.1", port + tls))
    if tls:
        s = ssl._create_unverified_context().wrap_socket(s)
    s.settimeout(1)
    time.sleep(0.02)  # the queue for new connections is short
    s.sendall(f"GET {mount} HTTP/1.0\r\nIcy-MetaData: 1\r\n\r\n".encode())
    return s


def read_all(s):
    got = b""
    try:
        while True:
            part = s.recv(65536)
            if not part:
                break
            got += part
    except socket.timeout:
        pass
    s.close()
    return got.partition(b"\r\n\r\n")[2]


def check(what, body):
    """Returns the titles; anything out of place is a failure."""
    titles, at = [], 0
    while at + INTERVAL < len(body):
        audio = body[at:at + INTERVAL]
        if audio.strip(AUDIO):
            return failed.append(f"{what}: title bytes in the audio at {at}") or titles
        at += INTERVAL
        size = body[at] * 16
        block = body[at + 1:at + 1 + size]
        at += 1 + size
        if size and len(block) == size:
            if not re.fullmatch(rb"StreamTitle='((Long \d+ x+)|(Short \d+)|)';\0*", block):
                return failed.append(f"{what}: broken title {block[:40]!r}...{block[-40:]!r}") or titles
            titles.append(block[13:21])
    return titles


def check_ogg(what, body):
    """Returns the serial numbers of the headers; every page has to be whole."""
    headers, at = [], 0
    while at + 27 < len(body):
        end = at + 27 + body[at + 26]
        end += sum(body[at + 27:end])
        page = body[at:end]
        if page[:4] != b"OggS" or (end <= len(body) and struct.unpack("<I", page[22:26])[0] != crc(page[:22] + bytes(4) + page[26:])):
            return failed.append(f"{what}: broken page at {at}: {page[:40]!r}") or headers
        serial = struct.unpack("<I", page[14:18])[0]
        if page[5] & 2:
            headers.append(serial)
        elif not headers or headers[-1] != serial:
            return failed.append(f"{what}: a page without its headers at {at}") or headers
        at = end
    return headers


def slow_listeners(what, mount, feed, then, check=check, least=1, tls=False):
    """Listeners that stop reading at different places, and read on after `then`."""
    listeners = [listen(mount, tls) for _ in range(LISTENERS)]
    time.sleep(0.3)
    feed()
    time.sleep(0.5)
    then()
    with concurrent.futures.ThreadPoolExecutor(LISTENERS) as pool:
        bodies = list(pool.map(read_all, listeners))
    before = len(failed)
    counts = [len(check(f"{what}, listener {n}", body)) for n, body in enumerate(bodies)]
    if min(counts) < least:
        failed.append(f"{what}: a listener got {min(counts)} titles, not {least} or more")
    del failed[before + 3:]  # three examples say enough


def checks():
    # The title changes with every buffer.
    s = source("/change.mp3")
    s.sendall(AUDIO * INTERVAL * 5)
    time.sleep(0.3)
    # A dropped listener misses titles: there are 150.
    def feed():
        for n in range(150):
            set_title("/change.mp3", long_title(n) if n % 2 else f"Short {n}")
            s.sendall(AUDIO * INTERVAL)
            time.sleep(0.003)
    slow_listeners("changing title", "/change.mp3", feed, lambda: None, least=140)
    slow_listeners("changing title over TLS", "/change.mp3", feed, lambda: None, least=140, tls=True)
    s.close()

    # The source leaves and the listeners go to one with a shorter title.
    second = source("/second.mp3")
    set_title("/second.mp3", "Short 1")
    second.sendall(AUDIO * INTERVAL * 20)
    first = source("/first.mp3")
    first.sendall(AUDIO * INTERVAL * 5)
    time.sleep(0.3)
    def feed():
        for n in range(150):
            set_title("/first.mp3", long_title(n))
            first.sendall(AUDIO * INTERVAL)
            time.sleep(0.003)
    def leave():
        first.close()
        for _ in range(20):
            time.sleep(0.05)
            second.sendall(AUDIO * INTERVAL)
    slow_listeners("moved listener", "/first.mp3", feed, leave)
    second.close()

    # The same for Ogg, where the title is in the headers of the stream.
    second = source("/second.ogg", "application/ogg")
    second.sendall(opus_headers(2, b"Short") + ogg_audio(2, 2, 60))
    first = source("/first.ogg", "application/ogg")
    first.sendall(opus_headers(1, b"x" * 60000) + ogg_audio(1, 2, 60))
    time.sleep(0.3)
    def leave():
        first.close()
        for n in range(20):
            time.sleep(0.05)
            second.sendall(ogg_audio(2, 62 + n, 1))
    slow_listeners("moved Ogg listener", "/first.ogg", lambda: None, leave, check_ogg, 2)
    second.close()

    # Another kind of stream: an on-demand relay is only known to be one when it runs.
    s = source("/change.mp3")
    first = source("/kind.ogg", "application/ogg")
    first.sendall(opus_headers(1, b"x" * 60000) + ogg_audio(1, 2, 60))
    text = source("/kind.txt", "text/plain")
    text.sendall(b"text\n" * 1000)
    webm = source("/kind.webm", "video/webm")
    webm.sendall(b"\x1a\x45\xdf\xa3\x84abcd\x18\x53\x80\x67\x01" + b"\xff" * 7)
    cluster = b"\x1f\x43\xb6\x75\x44\x00\xec\x43\xfd" + b"z" * 1021
    webm.sendall(cluster * 5)
    time.sleep(0.3)
    listeners = [listen(m) for m in ("/kind.ogg", "/kind.txt") for _ in range(10)]
    time.sleep(0.5)
    first.close()
    text.close()
    time.sleep(0.3)
    with concurrent.futures.ThreadPoolExecutor(20) as pool:
        done = pool.map(read_all, listeners)
        for _ in range(20):
            time.sleep(0.05)
            s.sendall(AUDIO * INTERVAL)
            webm.sendall(cluster)
    list(done)
    urllib.request.urlopen(f"http://127.0.0.1:{port}/status.xsl", timeout=5).read()


def main():
    d = tempfile.mkdtemp()
    cfg = open(template).read()
    cfg = re.sub(r"<port>\d+</port>", f"<port>{port}</port><so-sndbuf>16384</so-sndbuf></listen-socket>"
                 f"<listen-socket><port>{port + 1}</port><tls>1</tls><so-sndbuf>16384</so-sndbuf>", cfg, count=1)  # or the system keeps megabytes for a listener
    cfg = re.sub(r"<logdir>.*?</logdir>", f"<logdir>{d}</logdir><tls-certificate>{d}/cert.pem</tls-certificate>", cfg)
    root = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
    cfg = re.sub(r"<webroot>.*?</webroot>", f"<webroot>{root}/web</webroot>", cfg)
    cfg = re.sub(r"<adminroot>.*?</adminroot>", f"<adminroot>{root}/admin</adminroot>", cfg)
    cfg = re.sub(r"<(source|admin)-password>.*?<", r"<\1-password>testpw<", cfg)
    cfg = cfg.replace("</icecast>", MOUNTS + "</icecast>")
    cert = os.path.join(d, "cert.pem")
    subprocess.run(["openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-subj", "/CN=localhost", "-days", "2",
                    "-keyout", cert, "-out", cert + ".crt"], check=True, capture_output=True)
    with open(cert, "a") as f:
        f.write(open(cert + ".crt").read())
    path = os.path.join(d, "icecast.xml")
    with open(path, "w") as f:
        f.write(cfg)
    kw = {}
    if os.getuid() == 0:
        import pwd
        u = pwd.getpwnam("nobody")
        for p in (d, path, cert):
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
