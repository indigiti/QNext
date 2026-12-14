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
    end = int(time.time() // 300 * 300000)
    fixture = [{"time": end - (1500 - i) * 60000,
                "open": 100 + math.sin(i / 17), "high": 102 + math.sin(i / 17),
                "low": 98 + math.sin(i / 17), "close": 101 + math.sin(i / 17),
                "volume": 10, "final": True, "quality": "GOOD"}
               for i in range(1500)]
    higher = [{"time": group[0]["time"], "open": group[0]["open"],
               "high": max(b["high"] for b in group), "low": min(b["low"] for b in group),
               "close": group[-1]["close"], "volume": 50, "final": True, "quality": "GOOD"}
              for group in (fixture[i:i+5] for i in range(0, len(fixture), 5))]
    mtf = ('//@version=6\n// @qnext-confirmed-mtf-recompute\n'
           'indicator("Confirmed HTF fixture", overlay=true)\n'
           'htf = request.security(syminfo.tickerid, "5", close[1], lookahead=barmerge.lookahead_on)\n'
           'plot(htf, "HTF")\nplot(ta.ema(close, 9), "EMA")')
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
                secondary_reads = []
                def api(route):
                    url = urlparse(route.request.url)
                    name = url.path.rstrip("/").split("/")[-1]
                    calls.append(name)
                    query = parse_qs(url.query)
                    if name == "symbols":
                        data = symbols
                    elif name == "timeframes":
                        data = {"timeframes": ["1m", "5m"]}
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
                        frame = query.get("timeframe", ["1m"])[0]
                        if frame == "5m":
                            secondary_reads.append(frame)
                        assert frame in ("1m", "5m"), frame
                        source = higher if frame == "5m" else fixture
                        data = {"bars": [bar for bar in source if start <= bar["time"] < stop][-limit:]}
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
                # Compare real packaged worker and main-thread runtime models,
                # not only their constructor capabilities. Use separate browser
                # contexts for each run so no previous series cache can hide a
                # revised fixture. The historical lab must stay socket-free.
                def snapshot(target):
                    return target.evaluate("""async source => {
                      const result = await window.__QNEXT_WORKSPACE__.chart.runScript(source, {language:'pine'});
                      if (!result?.ok || !result.run) throw Error('MTF script failed');
                      try {
                        const output = {};
                        for (const title of ['HTF','EMA']) {
                          const series = await result.run.series(title);
                          if (!Array.isArray(series) || series.length < 100) throw Error(title + ' incomplete series');
                          output[title] = series.slice(-100).map(p => p !== null && typeof p === 'object' ? p.value : p);
                          if (!output[title].every(v => typeof v === 'number' && Number.isFinite(v))) throw Error(title + ' invalid values');
                        }
                        return output;
                      } finally { result.remove?.(); }
                    }""", mtf)

                def run_mode(mode):
                    target = browser.new_page(viewport={"width": 1440, "height": 900})
                    try:
                        target.add_init_script("window.__QNEXT_CONFIG__ = {pineEngine:" + json.dumps(mode) + "}")
                        target.route("**/qnext/api/v1/**", api)
                        target.on("websocket", lambda socket: sockets.append(socket.url))
                        target.goto(f"http://127.0.0.1:{server.server_port}/qnext/?indicator_lab=1")
                        target.wait_for_function("Boolean(window.__QNEXT_WORKSPACE__?.chart)", timeout=30000)
                        target.wait_for_function("window.__QNEXT_WORKSPACE__.chart.replay?.bounds?.first > 0", timeout=30000)
                        before = len(secondary_reads)
                        values = snapshot(target)
                        assert len(secondary_reads) > before, "No secondary request in " + mode
                        return values
                    finally:
                        target.close()

                def compare(a, b):
                    return max(abs(v-w) for title in ("HTF", "EMA") for v,w in zip(a[title],b[title]))

                before = len(secondary_reads)
                worker = snapshot(page)
                assert len(secondary_reads) > before, "Worker did not request HTF data"
                reference = run_mode("main")
                original_error = compare(worker, reference)
                assert original_error <= 1e-8, original_error
                page.close()
                # Change a confirmed secondary candle within the compared
                # tail while leaving every primary OHLCV row untouched.
                higher[-8]["close"] += 0.25
                revised_worker = run_mode("worker")
                revised_main = run_mode("main")
                revised_error = compare(revised_worker, revised_main)
                assert revised_error <= 1e-8, revised_error
                assert revised_worker["HTF"] != worker["HTF"], "Secondary revision not reflected"
                assert revised_worker["EMA"] == worker["EMA"], "Primary EMA changed unexpectedly"
                assert not sockets, sockets
                results["mtf"] = {"compared_per_series": 100, "original_max_error": original_error,
                                  "revised_max_error": revised_error, "secondary_reads": len(secondary_reads)}
                print(json.dumps({"scope": "packaged historical fixture", "results": results}))
                browser.close()
        finally:
            server.shutdown()
            server.server_close()


if __name__ == "__main__":
    main()
