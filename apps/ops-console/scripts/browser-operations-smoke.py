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
                        {"symbol": "RELIANCE", "name": "Reliance BSE", "provider_key": "BSE_EQ|INE002A01018"}
                    ]
                    data = {"version": "minute-saved", "enabled": True, "symbols": submitted["symbols"],
                            "max_symbols": 12, "activation": "restart_required"}
                else:
                    data = {"version": "minute-fixture", "enabled": False, "symbols": [],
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
                page.route("**/qnext/qnext-release.json", lambda r: r.fulfill(json={"version": "fixture", "commit": "fixture"}))
                page.goto(origin + "/qnext/admin/dashboard/")
                expect(page.locator("body")).to_have_attribute("data-ops-view", "dashboard")
                expect(page.locator("#ops-sidebar [data-workspace-toggle]")).to_have_count(8)
                expect(page.locator("#ops-sidebar [data-ops-nav]")).to_have_count(21)

                def navigate(view):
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
                navigate("storage")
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

                for view in ["market", "directory", "providers", "symbols", "routing", "sessions",
                             "pipeline", "candles", "synthetic", "indicators", "intelligence", "lab",
                             "jobs", "audit", "diagnostics", "settings", "security", "dashboard"]:
                    navigate(view)
                navigate("symbols")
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
                panel.locator('[data-minute="enabled"]').check()
                panel.locator('[data-minute="save"]').click()
                expect(panel.locator('[data-minute="status"]')).to_contain_text("Watchlist saved")
                assert ("/minute-watchlist", "PUT") in calls
                assert calls.count(("/service/restart", "POST")) == 1
                browser.close()
        finally:
            server.shutdown()
            server.server_close()


if __name__ == "__main__":
    main()
