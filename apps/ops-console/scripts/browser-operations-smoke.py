"""Exercise the packaged Admin in Chromium with isolated API fixtures.

No real credentials, deployment, runtime restart or file deletion occurs.
The PHP and supervisor tests independently exercise the server-side contracts.
"""
import functools
import http.server
import json
import tempfile
import threading
from pathlib import Path
from urllib.parse import parse_qs, urlparse

from playwright.sync_api import sync_playwright, expect


def main():
    dist = Path(__file__).resolve().parents[1] / "dist"
    assert (dist / "index.html").is_file()
    with tempfile.TemporaryDirectory() as root:
        web = Path(root) / "qnext"
        web.mkdir()
        (web / "admin").symlink_to(dist, target_is_directory=True)
        handler = functools.partial(http.server.SimpleHTTPRequestHandler, directory=root)
        server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), handler)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        origin = f"http://127.0.0.1:{server.server_port}"
        runtime = {"ok": True, "state": "active", "desired_state": "running", "operation": None}
        receipt = {"state": "WAITING_FOR_STOP", "scope": "recycle", "symbol": "all",
                   "date": "2026-11-13", "include_expired_recovery": True, "deleted_files": 3,
                   "reclaimed_bytes": 4096, "error": "Legacy request"}
        calls = []
        saved_minute = []
        feed_quality = ["GOOD"]
        stamp = "2026-12-12T00:00:00Z"

        def api(route):
            request = route.request
            name = parse_qs(urlparse(request.url).query).get("route", [""])[0]
            calls.append((name, request.method))
            if request.method in ("POST", "PUT", "DELETE"):
                assert request.headers.get("x-qnext-admin-request") == "1"
            if name == "/session":
                data = {"authenticated": True}
            elif name == "/setup-status":
                data = {"initialized": True}
            elif name == "/status":
                data = {"release": {"current": "fixture", "available": [], "mode": "direct"},
                        "service": runtime,
                        "marketCore": {x: {"ok": True} for x in ("health", "ready", "version")},
                        "storageRoot": "/fixture/storage", "configPath": "/fixture/config",
                        "host": {"processControl": False, "cronControl": True, "controlMode": "cron",
                                 "helperAvailable": True, "helperPath": "/fixture/helper",
                                 "cronCommand": "fixture", "supervisor_identity": {"state": "MATCH", "checked_at": stamp}}}
            elif name == "/service/restart":
                runtime["operation"] = {"request_id": "a"*32, "action": "restart", "state": "QUEUED",
                                        "requested_at": stamp, "checked_at": stamp}
                data = {"ok": True, "action": "restart", "output": "queued", "operation": runtime["operation"]}
            elif name == "/storage-days/recycle":
                assert request.post_data_json["confirm"] == "PERMANENTLY REMOVE EXPIRED HISTORY AND JOURNALS"
                receipt.update(state="QUEUED", error="")
                data = {**receipt, "ok": True}
            elif name.startswith("/storage-days"):
                route.fulfill(status=503, json={"error": "Fixture inventory unavailable"})
                return
            elif name == "/storage-operation":
                data = {"symbol": "NSE_NIFTY50", "symbols": ["NSE_NIFTY50"], "days": [],
                        "complete": True, "minimum_age_days": 10, "manual_actions_enabled": True,
                        "actions_enabled": False, "manual_pending": True, "manual_remove": receipt,
                        "notice": "Fixture", "recycle_dispatch": {"state": "DISPATCHED",
                        "heartbeat_age_seconds": 10, "checked_at": stamp}}
            elif name == "/storage-policy":
                if request.method == "POST":
                    assert request.post_data_json["expected_version"] == "policy-fixture"
                    route.fulfill(status=409, json={"error": "Storage policy changed; reload before saving"})
                    return
                data = {"version": "policy-fixture", "actions_enabled": True, "maintenance": {},
                        "policy": {"schema": "QNEXT.STORAGE.POLICY/1", "raw_days": None,
                                   "online_recycle_daily": False, "raw_capture": "off",
                                   "option_sampling": "off", "archive_enabled": False,
                                   "archive_after_days": 7, "research_auto_retire": False,
                                   "chart_cleanup": "off", "chart_cleanup_run": "",
                                   "log_rotation_enabled": True, "log_expiry_enabled": False,
                                   "log_keep_days": 30, "quant_quarantine_days": None,
                                   "lab_quarantine_days": None, "warning_percent": 80,
                                   "critical_percent": 90}}
            elif name == "/minute-watchlist":
                if request.method == "PUT":
                    submitted = request.post_data_json
                    assert submitted["expected_version"] == "minute-fixture"
                    assert submitted["enabled"] is True and submitted["symbols"] == [
                        {"symbol": "RELIANCE", "name": "Reliance Industries", "provider_key": "NSE_EQ|INE002A01018"},
                        {"symbol": "RELIANCE", "name": "Reliance BSE", "provider_key": "BSE_EQ|INE002A01018", "disabled": True}
                    ]
                    saved_minute[:] = submitted["symbols"]
                    data = {"version": "minute-saved", "enabled": True, "symbols": submitted["symbols"],
                            "max_symbols": 12, "activation": "restart_required"}
                else:
                    data = {"version": "minute-saved" if saved_minute else "minute-fixture", "enabled": bool(saved_minute), "symbols": saved_minute,
                            "max_symbols": 12, "activation": "restart_required"}
            elif name.startswith("/instrument-search/NSE/"):
                data = {"instruments": [{"name": "Reliance Industries", "exchange": "NSE", "segment": "NSE_EQ",
                                         "trading_symbol": "RELIANCE", "instrument_key": "NSE_EQ|INE002A01018", "instrument_type": "EQ"}],
                        "page": {"page_number": 1, "total_pages": 1, "total_records": 1}, "observed_at": stamp}
            elif name.startswith("/instrument-search/BSE/"):
                data = {"instruments": [{"name": "Reliance BSE", "exchange": "BSE", "segment": "BSE_EQ",
                                         "trading_symbol": "RELIANCE", "instrument_key": "BSE_EQ|INE002A01018", "instrument_type": "EQ"}],
                        "page": {"page_number": 1, "total_pages": 1, "total_records": 1}, "observed_at": stamp}
            elif name == "/config-snapshot":
                data = {"config": {"timeframes": ["1m"], "nifty": {}, "synthetic": {}}, "version": "fixture"}
            elif name == "/candle-timeframes":
                data = {"version": "fixture", "available": ["1s", "5s", "15s", "30s", "1m", "5m"],
                        "enabled": ["5s", "15s", "1m"], "protected": ["5s", "1m"],
                        "defaults": ["5s", "1m"], "recording_ids": ["NSE:NIFTY50"],
                        "one_second_disabled": []}
            elif name == "/chart-timeframes":
                data = {"version": "fixture", "available": ["1s", "5s", "15s", "1m"],
                        "enabled": ["5s", "1m"], "candleEnabled": ["5s", "15s", "1m"],
                        "defaults": ["5s", "1m"]}
            elif name == "/active-markets":
                data = {"available": ["NIFTY"], "active": ["NIFTY"], "version": "fixture"}
            else:
                route.fulfill(status=503, json={"error": "Fixture capability not available"})
                return
            route.fulfill(status=200, json=data)

        try:
            with sync_playwright() as playwright:
                browser = playwright.chromium.launch()
                page = browser.new_page(viewport={"width": 1440, "height": 1000})
                page.route("**/admin/api/index.php?*", api)
                page.route("**/qnext/api/v1/**", lambda r: r.fulfill(status=503, json={"error": "Fixture offline"}))
                page.route("**/qnext/api/v1/symbols/", lambda r: r.fulfill(json={"symbols": [
                    {"instrument_id": "NSE:NIFTY50", "ticker": "NIFTY", "exchange": "NSE", "type": "index"},
                    {"instrument_id": "QNEXT:NIFTY-SYN+", "ticker": "NIFTY-SYN+", "exchange": "QNEXT", "synthetic": True},
                    {"instrument_id": "OKX:XAU-USDT-SWAP", "ticker": "XAU-USDT-SWAP", "exchange": "OKX", "type": "futures"}
                ]}))
                page.route("**/qnext/api/v1/feed-status/", lambda r: r.fulfill(json={
                    "markets": [{"symbol": "NIFTY", "exchange": "NSE",
                                 "underlying_instrument_id": "NSE:NIFTY50",
                                 "synthetic_instrument_id": "QNEXT:NIFTY-SYN"}],
                    "direct_feeds": {"feeds": [
                        {"spec": {"instrument_id": "OKX:XAU-USDT-SWAP", "adapter": "okx-swap", "enabled": True},
                         "exchange": "OKX", "provider": "OKX", "active": True},
                        {"spec": {"instrument_id": "OKX:DISABLED", "adapter": "okx-swap", "enabled": False},
                         "exchange": "OKX", "provider": "OKX", "active": False}
                    ]},
                    "telemetry": {"instruments": {"NSE:NIFTY50": {"provider": "upstox", "quality": feed_quality[0],
                        "last_event_time_ms": 1797033600000}}, "runtime": {"history": {"persistence": {"pending": 0}}}}
                }))
                page.route("**/qnext/qnext-release.json", lambda r: r.fulfill(json={"version": "fixture", "commit": "fixture"}))
                page.goto(origin + "/qnext/admin/dashboard/")
                expect(page.locator("body")).to_have_attribute("data-ops-view", "dashboard")
                expect(page.locator("#ops-sidebar [data-workspace-toggle]")).to_have_count(7)
                expect(page.locator("#ops-sidebar [data-ops-nav]")).to_have_count(19)
                expect(page.locator('#ops-sidebar [data-ops-nav="intelligence"], #ops-sidebar [data-ops-nav="lab"]')).to_have_count(0)

                # Real browser geometry, not a selector-only CSS contract.
                def assert_full_width(selector):
                    bounds = page.locator(selector).bounding_box()
                    grid = page.locator("#ops-content-grid").bounding_box()
                    assert bounds and grid and bounds["width"] >= grid["width"] * 0.90, (selector, bounds, grid)
                    assert page.evaluate("document.documentElement.scrollWidth <= innerWidth + 2")

                expect(page.locator("#universal-symbol-count")).to_have_text("3")
                expect(page.locator("#universal-market-activity")).to_contain_text("NSE:NIFTY50")
                activity = page.locator("#universal-market-activity")
                expect(activity.locator("tr")).to_have_count(4)
                expect(activity.locator("tr").filter(has_text="NSE:NIFTY50")).to_contain_text("GOOD")
                page.evaluate("""() => { window.__fixtureActivityRow = document.querySelector('#universal-market-activity tr'); }""")
                feed_quality[0] = "DEGRADED"
                expect(activity.locator("tr").filter(has_text="NSE:NIFTY50")).to_contain_text("DEGRADED", timeout=15000)
                assert page.evaluate("""() => window.__fixtureActivityRow === document.querySelector('#universal-market-activity tr')"""), "Telemetry refresh replaced an unchanged instrument row"
                feed_quality[0] = "GOOD"
                expect(activity.locator("tr").filter(has_text="QNEXT:NIFTY-SYN+")).to_contain_text("—")
                expect(activity).to_contain_text("OKX:XAU-USDT-SWAP")
                expect(activity).not_to_contain_text("OKX:DISABLED")
                expect(page.locator("#universal-pending")).to_have_text("0")
                assert_full_width("#ops-dashboard-card")
                expect(page.locator("#universal-readiness")).to_have_text("PASS / PASS")
                expect(activity.locator("tr").filter(has_text="QNEXT:NIFTY-SYN+")).to_contain_text("No observation")
                # Collapsed groups must not stretch grid tracks to fill the sidebar.
                assert page.evaluate("""() => {
                    const nav = document.querySelector('#ops-nav-region');
                    const groups = [...nav.querySelectorAll('.ops-nav-group')].filter(g => !g.hidden);
                    return getComputedStyle(nav).alignContent === 'start' &&
                        groups.every(g => g.getBoundingClientRect().height < 100) &&
                        nav.querySelector('[data-ops-nav="dashboard"]').getBoundingClientRect().height < 60;
                }"""), "Collapsed sidebar stretches navigation tracks"
                market_group = page.locator('[data-workspace-toggle="market"]')
                market_group.click()
                expect(market_group).to_have_attribute("aria-expanded", "true")
                assert page.evaluate("localStorage.getItem('qnext-ops-group-v1:market') === 'false'")
                market_group.click()
                expect(market_group).to_have_attribute("aria-expanded", "false")
                for theme in ("light", "dark"):
                    page.evaluate("(theme) => document.documentElement.dataset.qnextTheme = theme", theme)
                    assert page.evaluate("""() => {
                        const button = document.querySelector('.universal-quick button');
                        return getComputedStyle(button).backgroundColor ===
                            getComputedStyle(document.querySelector('.universal-overview')).backgroundColor;
                    }"""), (theme, "Shortcut background escaped theme scope")
                assert_full_width("#ops-dashboard-card")


                def navigate(view):
                    toggle = page.locator("#ops-sidebar-toggle")
                    if toggle.is_visible() and not page.locator("body").evaluate("(el) => el.classList.contains('ops-nav-open')"):
                        toggle.click()
                    target = page.locator(f'#ops-sidebar [data-ops-nav="{view}"]')
                    if not target.is_visible():
                        target.locator("..").locator("[data-workspace-toggle]").click()
                    target.click()
                    expect(page.locator("body")).to_have_attribute("data-ops-view", view)

                navigate("runtime")
                expect(page.locator('[data-service="restart"]')).to_be_enabled()
                page.locator('[data-service="restart"]').click()
                expect(page.locator("#runtime-operation-result")).to_contain_text("QUEUED")
                expect(page.locator('[data-service="restart"]')).to_be_disabled()
                runtime["operation"]["state"] = "SUCCEEDED"
                expect(page.locator("#runtime-operation-result")).to_contain_text("SUCCEEDED", timeout=15000)
                expect(page.locator('[data-service="restart"]')).to_be_enabled()

                navigate("releases")
                expect(page.locator("#activate")).to_be_disabled()
                navigate("pipeline")
                expect(page.locator("#flow-operational")).to_be_visible()
                expect(page.locator("#flow-advanced")).not_to_have_attribute("open", "")
                expect(page.locator("#flow-cert-rows")).not_to_be_visible()
                page.locator("#flow-advanced > summary").click()
                expect(page.locator("#flow-cert-rows")).to_be_visible()
                navigate("storage")
                expect(page.locator("#storage-candle-details")).not_to_have_attribute("open", "")
                expect(page.locator("#storage-breakdown-details")).not_to_have_attribute("open", "")
                expect(page.locator("#storage-health-categories")).to_be_empty()
                expect(page.locator("#recycle-storage")).to_be_enabled()
                page.once("dialog", lambda dialog: dialog.accept())
                page.locator("#recycle-storage").click()
                expect(page.locator("#recycle-state")).to_have_text("Queued")
                expect(page.locator("#recycle-storage")).to_be_disabled()
                assert ("/storage-days/recycle", "POST") in calls
                assert ("/service/stop", "POST") not in calls

                verify = page.locator("#policy-verify")
                # Reveal the existing advanced verification controls.
                verify.evaluate("(el) => { for (let p = el.parentElement; p; p = p.parentElement) if (p.tagName === 'DETAILS') p.open = true; }")
                expect(verify).to_be_enabled()
                page.once("dialog", lambda dialog: dialog.accept())
                verify.click()
                expect(page.locator("#policy-message")).to_contain_text("Policy not confirmed saved")
                assert ("/storage-policy", "POST") in calls
                assert ("/service/stop", "POST") not in calls

                views = ["market", "directory", "providers", "symbols", "routing", "sessions",
                         "pipeline", "candles", "synthetic", "indicators",
                         "jobs", "audit", "diagnostics", "settings", "security", "dashboard",
                         "runtime", "releases", "storage"]
                for width in (1440, 1024, 390):
                    page.set_viewport_size({"width": width, "height": 1000})
                    for view in views:
                        navigate(view)
                        # All 19 routes must retain ownership at desktop/tablet/mobile.
                        assert page.locator(f'main.grid > [data-ops-view="{view}"]:visible').count() > 0, (width, view)
                        assert page.locator(f'main.grid > [data-ops-view]:not([data-ops-view="{view}"]):visible').count() == 0, (width, view)
                        assert page.locator('.ops-screen-frame:not(:has(.ops-market-scope)):has(.ops-screen-sections[hidden]):visible').count() == 0, (width, view)
                        assert page.evaluate("document.documentElement.scrollWidth <= innerWidth + 2"), (width, view, page.evaluate("Array.from(document.querySelectorAll('main *')).filter(e => e.getBoundingClientRect().right > innerWidth + 2 && e.getBoundingClientRect().width).slice(0,12).map(e => [e.tagName,e.id,e.className])"))
                page.set_viewport_size({"width": 1440, "height": 1000})
                navigate("indicators")
                expect(page.locator("#indicator-lab-host iframe")).to_have_count(0)
                page.route("**/qnext/?indicator_lab=1", lambda r: r.fulfill(content_type="text/html", body="<h1>Fixture chart</h1>"))
                page.locator("#indicator-lab-open").click()
                expect(page.locator("#indicator-lab-host iframe")).to_have_count(1)
                expect(page.locator("#indicator-lab-host iframe")).to_have_attribute("src", "/qnext/?indicator_lab=1")
                navigate("candles")
                expect(page.locator("#indicator-lab-host iframe")).to_have_count(0)
                expect(page.locator('#candle-timeframes-grid input[value="5s"]')).to_have_count(1)
                expect(page.locator('#candle-timeframes-grid input[value="5s"]')).to_be_disabled()
                expect(page.locator('#candle-timeframes-grid input[value="1m"]')).to_be_disabled()
                expect(page.locator('#candle-timeframes-grid details')).not_to_have_attribute("open", "")
                expect(page.locator("#chart-timeframes-card")).not_to_be_visible()
                navigate("settings")
                expect(page.locator("#chart-timeframes-card")).to_be_visible()
                expect(page.locator("#candle-timeframes-card")).not_to_be_visible()
                engine = page.locator("#workspace-chart-engine")
                engine.select_option("vela")
                expect(page.locator("#workspace-lightweight-layout-field")).not_to_be_visible()
                engine.select_option("lightweight")
                expect(page.locator("#workspace-lightweight-layout-field")).to_be_visible()
                navigate("symbols")
                expect(page.locator("#universal-directory-rows")).to_contain_text("NSE:NIFTY50")
                for width in [1440, 1920, 1024, 390]:
                    page.set_viewport_size({"width": width, "height": 1000})
                    assert_full_width("#universal-market-directory")
                    left = page.locator(".directory-registry").bounding_box()
                    right = page.locator(".directory-tools").bounding_box()
                    assert left and right
                    if width >= 1440:
                        assert right["x"] > left["x"] + left["width"] - 2
                    else:
                        assert right["y"] >= left["y"] + left["height"] - 2
                page.set_viewport_size({"width": 1440, "height": 1000})
                panel = page.locator("#indian-instrument-search")
                panel.locator("summary").click()
                expect(panel.locator('[data-minute="enabled"]')).to_be_enabled()
                panel.locator('input[type="search"]').fill("RELIANCE")
                panel.locator('form button').click()
                panel.get_by_role("button", name="Add to 1m").click()
                panel.locator('form select').select_option("BSE")
                panel.locator('form button').click()
                expect(panel.locator('[data-search-rows]')).to_contain_text("BSE_EQ")
                panel.get_by_role("button", name="Add to 1m").click()
                expect(panel.locator('[data-minute="rows"]')).to_contain_text("BSE:RELIANCE")
                bse = panel.locator('[data-minute="rows"] tr').filter(has_text="BSE:RELIANCE")
                bse.get_by_role("button", name="Disable", exact=True).click()
                expect(bse.get_by_role("button", name="Enable", exact=True)).to_be_visible()
                panel.locator('[data-minute="enabled"]').check()
                panel.locator('[data-minute="save"]').click()
                expect(panel.locator('[data-minute="status"]')).to_contain_text("Watchlist saved")
                expect(page.locator("#universal-directory-rows")).to_contain_text("BSE:RELIANCE")
                expect(page.locator("#universal-directory-rows")).to_contain_text("Saved ON")
                expect(page.locator("#universal-directory-rows tr").filter(has_text="BSE:RELIANCE")).to_contain_text("Saved OFF")
                assert ("/minute-watchlist", "PUT") in calls
                assert calls.count(("/service/restart", "POST")) == 1
                browser.close()
        finally:
            server.shutdown()
            server.server_close()


if __name__ == "__main__":
    main()
