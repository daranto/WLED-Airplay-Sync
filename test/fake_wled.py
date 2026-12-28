"""WLED-Attrappe: /json/cfg wie 16.1.0, UDP-Empfang, simuliertes Mikrofon (Sendemodus)."""
import collections, json, os, socket, struct, sys, threading, time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

DELAY = float(sys.argv[1]) if len(sys.argv) > 1 else 0.15  # Schallverzögerung
cfg = {"nw": {"linked_remote": ["aabbccddeeff"]},
       "hw": {"led": {"total": 60, "maxpwr": 850, "fps": 60, "rgbwm": 3, "ins": []}},
       "light": {"gc": {"bri": 1, "col": 2.8, "val": 2.8}},
       "um": {"AudioReactive": {"enabled": True, "digitalmic": {"type": 1, "pin": [32, 15, 14, -1]},
                                "sync": {"port": 11988, "mode": 0}}}}
if os.getenv("NO_MIC"): del cfg["um"]["AudioReactive"]["digitalmic"]
stats = {"packets": 0, "modes": [], "posts": [], "rx": []}

class H(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    def log_message(self, *a): pass
    def out(self, o):
        d = json.dumps(o).encode()
        self.send_response(200); self.send_header("Content-Length", str(len(d))); self.end_headers(); self.wfile.write(d)
    def do_GET(self): self.out(stats if self.path == "/stats" else cfg)
    def do_POST(self):
        p = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        cfg["um"] = p["um"]; m = p["um"]["AudioReactive"]["sync"]["mode"]
        stats["modes"].append([round(time.time(), 2), m]); stats["posts"].append(p)
        print("Modus", m, flush=True); self.out({"success": True})

def rx():
    s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); s.bind(("", 11988))
    while True:
        d, a = s.recvfrom(256)
        if len(d) == 44 and d[:6] == b"00002\0" and cfg["um"]["AudioReactive"]["sync"]["mode"] == 2:
            stats["packets"] += 1
            if os.getenv("FORWARD"): s.sendto(d, (os.environ["FORWARD"], 11999))
            stats["rx"] = (stats["rx"] + [[time.time(), d[16], struct.unpack_from("<f", d, 8)[0], list(d[18:34])]])[-3000:]

def mic():
    """Gerät 1 hört, was Gerät 2 gerade als Licht zeigt: Licht-Zeitpunkt + DELAY, plus WLED-Laufzeiten."""
    i = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); i.bind(("", 11999))
    o = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    q = collections.deque()
    def recv():
        while True:
            d = i.recv(256); q.append((time.time() + DELAY + (25 + 27) / 1000, d))
    threading.Thread(target=recv, daemon=True).start()
    while True:
        time.sleep(0.002)
        while q and q[0][0] <= time.time():
            d = q.popleft()[1]
            if cfg["um"]["AudioReactive"]["sync"]["mode"] == 1: o.sendto(d, ("239.0.0.1", 11988))

threading.Thread(target=rx, daemon=True).start(); threading.Thread(target=mic, daemon=True).start()
ThreadingHTTPServer(("", 80), H).serve_forever()
