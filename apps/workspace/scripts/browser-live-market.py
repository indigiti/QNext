"""Built Vela deterministic live-market smoke. No external feeds or credentials."""
import functools
import http.server
import tempfile
import threading
import time
from pathlib import Path
from urllib.parse import urlparse, parse_qs
import json
from playwright.sync_api import sync_playwright

def main():
    dist = Path(__file__).resolve().parents[1] / "dist"
    assert (dist / "index.html").is_file()
    identities = [("NSE:NIFTY50", "NIFTY", False), ("QNEXT:NIFTY-SYN", "NIFTY-SYN", True),
                  ("QNEXT:NIFTY-SYN+", "NIFTY-SYN+", True)]
    symbols = [{"instrument_id": ident, "ticker": ticker, "description": ticker,
                "exchange": "NSE", "prefix": ident.split(":")[0], "type": "index",
                "currency": "INR", "timezone": "Asia/Kolkata", "calendar_id": "NSE_EQ",
                "synthetic": synthetic} for ident, ticker, synthetic in identities]
    with tempfile.TemporaryDirectory() as root:
        (Path(root) / "qnext").symlink_to(dist, target_is_directory=True)
        server = http.server.ThreadingHTTPServer(("127.0.0.1", 0),
            functools.partial(http.server.SimpleHTTPRequestHandler, directory=root))
        threading.Thread(target=server.serve_forever, daemon=True).start()
        try:
            with sync_playwright() as pw:
                browser = pw.chromium.launch()
                try:
                    for ident, ticker, _ in identities:
                        for frame, step in (("5s", 5000), ("1m", 60000)):
                            page = browser.new_page(viewport={"width":1280,"height":900})
                            try:
                                anchor = int(time.time()*1000)//step*step
                                history, sockets, errors, requests, warnings = [], [], [], [], []
                                def bar(at, close):
                                    return {"time":at,"open":close-1,"high":close+2,"low":close-3,
                                            "close":close,"volume":42,"final":True,"quality":"GOOD","revision":1}
                                fixture = [bar(anchor-(120-i)*step, 25000+i) for i in range(120)]
                                def api(route):
                                    url = urlparse(route.request.url)
                                    name = url.path.rstrip("/").split("/")[-1]
                                    q = parse_qs(url.query)
                                    requests.append((name, q))
                                    data = {}
                                    if name == "symbols": data = {"symbols":symbols}
                                    elif name == "timeframes": data = {"timeframes":["5s","1m"],"server_time_ms":int(time.time()*1000)}
                                    elif name == "workspace-settings": data = {"chartEngine":"vela","lightweightLayout":1,"lightweightSync":True}
                                    elif name == "indicators": data = {"indicators":[]}
                                    elif name == "calendar": data = {"windows":[[anchor-86400000*30,anchor+86400000]],"timezone":"Asia/Kolkata","calendar_id":"NSE_EQ","version":"fixture","session":"regular"}
                                    elif name == "bars":
                                        start = int(q.get("from_ms",[0])[0])
                                        end = int(q.get("to_ms",[anchor])[0])
                                        limit = int(q.get("limit",[1500])[0])
                                        values = [b for b in fixture if start <= b["time"] < end][-limit:]
                                        if values: history.append((q.get("instrument_id",[""])[0],q.get("timeframe",[""])[0]))
                                        data = {"bars":values}
                                    route.fulfill(json=data)
                                def on_socket(ws):
                                    def on_message(raw):
                                        msg = json.loads(raw)
                                        if msg.get("op") != "subscribe": return
                                        stream = "fixture-" + str(len(sockets))
                                        sockets.append((msg["symbol"],msg["timeframe"],stream,ws))
                                        ws.send(json.dumps({"op":"subscribed","symbol":msg["symbol"],"timeframe":msg["timeframe"],"stream_id":stream,"seq":0}))
                                    ws.on_message(on_message)
                                page.on("pageerror", lambda error: errors.append(str(error)))
                                page.on("console", lambda msg: warnings.append(msg.text) if msg.type in ("warning", "error") else None)
                                # Vela native picker uses prefix:ticker, while the provider resolves
                                # the canonical instrument ID for history and WebSocket requests.
                                chart_symbol = ident.split(":")[0] + ":" + ticker
                                page.add_init_script("window.__QNEXT_CONFIG__="+json.dumps({"chartEngine":"vela","symbol":chart_symbol,"timeframe":frame}))
                                page.route("**/qnext/api/v1/**", api)
                                page.route("**/qnext/admin/api/index.php?route=*", lambda route: route.fulfill(json={"targets": []}))
                                page.route_web_socket("**/api/v1/stream*", on_socket)
                                page.goto(f"http://127.0.0.1:{server.server_port}/qnext/")
                                page.wait_for_function("Boolean(window.__QNEXT_WORKSPACE__?.chart) && [...document.querySelectorAll('#app canvas')].some(c=>c.width>100&&c.height>100)",timeout=30000)
                                deadline = time.monotonic()+20
                                match = None
                                while time.monotonic()<deadline:
                                    match = next((s for s in sockets if s[:2]==(ident,frame)),None)
                                    if match and (ident,frame) in history: break
                                    page.wait_for_timeout(100)
                                assert match and (ident,frame) in history, (ident,frame,history,[s[:3] for s in sockets],requests[-20:],errors,warnings[-20:],page.evaluate("window.__QNEXT_WORKSPACE__.chart.market"))
                                match[3].send(json.dumps({"op":"update","stream_id":match[2],"seq":1,"bar":bar(anchor,25124.56)}))
                                page.wait_for_function("""([id,tf,at])=>{try{const r=JSON.parse(localStorage.getItem('qnext.browser-receipt.v1'));return r?.instrument_id===id&&r.timeframe===tf&&r.open_ms===at;}catch{return false}}""",
                                    arg=[ident,frame,anchor],timeout=15000)
                                assert not errors, errors
                                print("BUILT_VELA_LIVE_PASS",ticker,frame)
                            finally: page.close()
                finally: browser.close()
        finally:
            server.shutdown()
            server.server_close()
if __name__ == "__main__":
    main()
