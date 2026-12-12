"""Actual built Vela/Pine worker lab smoke, with local deterministic API data.

No real provider, credentials, live stream, or production state. Timing is
fixture evidence only; do not treat it as a live latency or CPU SLA.
"""
import functools
import http.server
import json
import math
import tempfile
import threading
import time
from pathlib import Path
from urllib.parse import parse_qs, urlparse

from playwright.sync_api import sync_playwright


def main():
    dist = Path(__file__).resolve().parents[1] / "dist"
    assert (dist / "index.html").is_file()
    end = int(time.time() // 60 * 60000)
    fixture = [{"time": end - (1500 - i) * 60000,
                "open": 100 + math.sin(i / 17), "high": 102 + math.sin(i / 17),
                "low": 98 + math.sin(i / 17), "close": 101 + math.sin(i / 17),
                "volume": 10, "final": True, "quality": "GOOD"}
               for i in range(1500)]
    native = json.dumps({"schema": "QNEXT.INDICATOR/1", "id": "adaptive-ema-qalg",
                         "kind": "adaptive-ema-qalg", "name": "Native fixture",
                         "defaults": {"emaLength": 9, "priceSource": "close"}})
    pine = '//@version=6\nindicator("Pine fixture", overlay=true)\nplot(ta.ema(close, 9), "Test EMA")'
    symbols = {"symbols": [{"instrument_id": "NSE:NIFTY", "ticker": "NIFTY",
                            "description": "NIFTY fixture", "exchange": "NSE", "prefix": "NSE",
                            "type": "index", "currency": "INR", "timezone": "Asia/Kolkata",
                            "calendar_id": "NSE_EQ", "synthetic": False}]}
    with tempfile.TemporaryDirectory() as root:
        (Path(root) / "qnext").symlink_to(dist, target_is_directory=True)
        handler = functools.partial(http.server.SimpleHTTPRequestHandler, directory=root)
        server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), handler)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        try:
            with sync_playwright() as pw:
                browser = pw.chromium.launch()
                page = browser.new_page(viewport={"width": 1440, "height": 900})
                calls = []
                def api(route):
                    url = urlparse(route.request.url)
                    name = url.path.rstrip("/").split("/")[-1]
                    calls.append(name)
                    query = parse_qs(url.query)
                    if name == "symbols":
                        data = symbols
                    elif name == "timeframes":
                        data = {"timeframes": ["1m"]}
                    elif name == "workspace-settings":
                        data = {"chartEngine": "vela", "lightweightLayout": 1, "lightweightSync": True}
                    elif name == "indicators":
                        data = {"indicators": []}
                    elif name == "calendar":
                        data = {"windows": [[fixture[0]["time"], end]], "timezone": "Asia/Kolkata",
                                "calendar_id": "NSE_EQ", "version": "fixture", "session": "regular"}
                    elif name == "bars":
                        start = int(query.get("from_ms", [0])[0])
                        stop = int(query.get("to_ms", [end])[0])
                        limit = int(query.get("limit", [1500])[0])
                        data = {"bars": [bar for bar in fixture if start <= bar["time"] < stop][-limit:]}
                    else:
                        data = {}
                    route.fulfill(json=data)
                page.route("**/qnext/api/v1/**", api)
                sockets = []
                page.on("websocket", lambda socket: sockets.append(socket.url))
                page.goto(f"http://127.0.0.1:{server.server_port}/qnext/?indicator_lab=1&indicator_profile=1")
                page.wait_for_function("Boolean(window.__QNEXT_WORKSPACE__?.chart)", timeout=30000)
                page.wait_for_function("window.__QNEXT_WORKSPACE__.chart.replay?.bounds?.first > 0", timeout=30000)
                results = page.evaluate("""async ({native, pine}) => {
                    const chart = window.__QNEXT_WORKSPACE__.chart;
                    const out = [];
                    const tails = [];
                    for (const [language, source, title] of [['qnext', native, 'EMA'], ['pine', pine, 'Test EMA']]) {
                      const start = performance.now();
                      const result = await chart.runScript(source, {language});
                      if (!result?.ok || !result.run) throw Error(language + ' script failed');
                      try {
                        const points = await result.run.series(title);
                        if (!Array.isArray(points) || !points.length) throw Error(language + ' produced no series');
                        const tail = points.slice(-100).map(p => p !== null && typeof p === 'object' ? p.value : p);
                        if (tail.length !== 100 || !tail.every(v => typeof v === 'number' && Number.isFinite(v))) throw Error(language + ' incomplete numerical tail');
                        tails.push(tail);
                        out.push({language, points: points.length, elapsed_ms: performance.now() - start});
                      } finally { result.remove?.(); }
                    }
                    const maxError = Math.max(...tails[0].map((v,i) => Math.abs(v - tails[1][i])));
                    if (maxError > 1e-8) throw Error('Native/Pine EMA parity: ' + maxError);
                    return {series: out, compared: 100, max_error: maxError};
                }""", {"native": native, "pine": pine})
                assert all(row["points"] > 0 and math.isfinite(row["elapsed_ms"]) for row in results["series"]), results
                assert "bars" in calls
                assert not sockets, sockets
                assert page.title() == "QNeXT Indicator Lab (historical)"
                print(json.dumps({"scope": "packaged historical fixture", "results": results}))
                browser.close()
        finally:
            server.shutdown()
            server.server_close()


if __name__ == "__main__":
    main()
