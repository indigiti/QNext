import unittest
from urllib.error import URLError

from qnext_local_acceptance import (
    inspect, identity, candle_sample, calendar_allows, parity, client, validate_window, rollup_parity, complete_bucket_window, DERIVED_FRAMES,
)

CORE, RELEASE = "a"*40, "b"*40
START, END = 1800000000000, 1800000120000
NOW = END + 60000
SOURCE, SYN, PLUS = "NSE:NIFTY50", "QNEXT:NIFTY-SYN", "QNEXT:NIFTY-SYN+"
MANIFEST = {"schema": "QNEXT.RELEASE/1", "commit": RELEASE,
            "component_identity": {"market_core": {"source_commit": CORE}}}
VERSION = {"commit": CORE, "started_at": "fixture"}


def bar(at):
    return {"time": at, "open": 100, "high": 101, "low": 99, "close": 100,
            "volume": 10, "final": True, "revision": 1, "quality": "GOOD",
            "volume_source": "FUTURES_PROXY", "volume_status": "OBSERVED"}


def fixture(path, query=None):
    if path == "/version":
        return VERSION
    if path == "/api/v1/feed-status":
        return {"nifty_instrument_id": SOURCE, "synthetic_instrument_id": SYN,
                "gap_recovery": {"attempts": 1, "successes": 1, "failures": 0,
                                 "exact_tick_replay": False}}
    if path == "/api/v1/symbols":
        return {"symbols": [{"instrument_id": SOURCE, "ticker": "NIFTY"},
                            {"instrument_id": SYN, "ticker": "NIFTY-SYN"},
                            {"instrument_id": PLUS, "ticker": "NIFTY-SYN+"}]}
    if path == "/api/v1/calendar":
        return {"version": "fixture", "session": "regular", "windows": [[START, END]]}
    if path == "/api/v1/bars":
        step = {"1s": 1000, "5s": 5000, "1m": 60000}[query["timeframe"]]
        return {"bars": [dict(bar(t), volume=step/1000*2) for t in range(START, END, step)]}
    raise AssertionError(path)


class LocalAcceptanceTests(unittest.TestCase):
    def run_report(self, get=fixture, instruments=None):
        return inspect(get, MANIFEST, RELEASE, instruments or [SOURCE, SYN, PLUS], START, END, NOW)

    def test_scope_and_selective_identity(self):
        result = self.run_report()
        self.assertEqual(result["status"], "PASS")
        self.assertFalse(result["full_live_certification"])
        self.assertEqual(len([x for x in result["checks"] if x["check"] == "coverage"]), 6)
        self.assertEqual(len([x for x in result["checks"] if x["check"] == "chart_volume_parity"]), 4)
        self.assertFalse(result["recovery"]["automatic_repair_authorized"])
        self.assertFalse(result["recovery"]["exact_tick_replay"])
        self.assertEqual(result["recovery"]["status"], "INCONCLUSIVE")

    def test_missing_history_and_duplicate_not_pass(self):
        def missing(path, query=None):
            payload = fixture(path, query)
            if path == "/api/v1/bars":
                payload["bars"].pop()
            return payload
        self.assertEqual(self.run_report(missing)["status"], "FAIL")
        with self.assertRaises(ValueError):
            candle_sample({"bars": [bar(START), bar(START)]}, START, END, 5000)

    def test_volume_missing_authority_and_mismatch(self):
        a = {START: bar(START)}
        self.assertEqual(parity(a, {START: dict(bar(START), volume_status="UNKNOWN")})["status"], "INCONCLUSIVE")
        self.assertEqual(parity(a, {START: dict(bar(START), volume=9)})["status"], "FAIL")
        self.assertEqual(parity({}, {})["status"], "INCONCLUSIVE")

    def test_calendar_and_scope_reject(self):
        self.assertFalse(calendar_allows({"session": "regular", "version": "v", "windows": [[START, END-1]]}, START, END))
        with self.assertRaises(ValueError):
            validate_window(START, END, END)
        with self.assertRaises(ValueError):
            self.run_report(instruments=[str(i) for i in range(9)])
        with self.assertRaises(ValueError):
            client("https://example.com", 5)

    def test_denial_is_inconclusive_not_symbol_failure(self):
        def denied(path, query=None):
            if path == "/api/v1/symbols":
                raise URLError("blocked")
            return fixture(path, query)
        self.assertEqual(self.run_report(denied)["status"], "INCONCLUSIVE")

    def test_wrong_component_and_restart(self):
        self.assertEqual(identity(MANIFEST, RELEASE, dict(VERSION, commit=RELEASE))["status"], "FAIL")
        calls = 0
        def restart(path, query=None):
            nonlocal calls
            if path == "/version":
                calls += 1
                return dict(VERSION, started_at=str(calls))
            return fixture(path, query)
        self.assertEqual(self.run_report(restart)["status"], "INCONCLUSIVE")

    def test_non_final_and_malformed_values(self):
        for changes in ({"final": "true"}, {"revision": True}, {"volume": float("nan")},
                        {"high": 98}, {"time": START+1}):
            with self.subTest(changes=changes), self.assertRaises(ValueError):
                candle_sample({"bars": [dict(bar(START), **changes)]}, START, END, 5000)

    def test_canonical_rollup_and_optional_seconds(self):
        result = inspect(fixture, MANIFEST, RELEASE, [SOURCE], START, END, NOW, one_second=[SOURCE])
        self.assertEqual(result["status"], "PASS")
        self.assertEqual(len([x for x in result["checks"] if x["check"] == "rollup_parity"]), 2)
        def mismatch(path, query=None):
            payload = fixture(path, query)
            if path == "/api/v1/bars" and query["timeframe"] == "1m":
                payload["bars"][0]["volume"] += 1
            return payload
        self.assertEqual(self.run_report(mismatch)["status"], "FAIL")
        self.assertEqual(rollup_parity({}, {START:bar(START)}, 5000, 60000)["status"], "INCONCLUSIVE")
        with self.assertRaises(ValueError):
            inspect(fixture, MANIFEST, RELEASE, [SOURCE], START, END, NOW, one_second=[SYN])

    def test_derived_session_aligned_parity_and_missing_or_bad_candle(self):
        # Two minute-aligned audit minutes; the 45s buckets start at the
        # exchange session anchor rather than an arbitrary audit start.
        def derived_fixture(path, query=None):
            if path == "/api/v1/bars" and query["timeframe"] in DERIVED_FRAMES:
                step = DERIVED_FRAMES[query["timeframe"]][1]
                return {"bars": [dict(bar(t), volume=step/1000*2)
                                 for t in range(query["from_ms"], query["to_ms"], step)]}
            return fixture(path, query)
        report = inspect(derived_fixture, MANIFEST, RELEASE, [SOURCE],
                         START, END, NOW, derived=["10s","45s","2m"])
        self.assertEqual(report["status"], "PASS")
        self.assertEqual([r["observed"] for r in report["checks"]
                          if r["check"] == "derived_coverage"], [12, 2, 1])
        self.assertEqual(complete_bucket_window(START+60000, START+180000, START, 45000),
                         (START+90000, START+180000))
        def bad(path, query=None):
            payload = derived_fixture(path, query)
            if path == "/api/v1/bars" and query["timeframe"] == "10s":
                payload["bars"][0]["close"] += .5
            return payload
        self.assertEqual(inspect(bad, MANIFEST, RELEASE, [SOURCE], START, END, NOW,
                                 derived=["10s"])["status"], "FAIL")
        def missing(path, query=None):
            payload = derived_fixture(path, query)
            if path == "/api/v1/bars" and query["timeframe"] == "10s":
                payload["bars"].pop()
            return payload
        self.assertEqual(inspect(missing, MANIFEST, RELEASE, [SOURCE], START, END, NOW,
                                 derived=["10s"])["status"], "FAIL")
        self.assertEqual(inspect(derived_fixture, MANIFEST, RELEASE, [SOURCE],
                                 START, END, NOW, derived=["5m"])["status"], "INCONCLUSIVE")
        with self.assertRaises(ValueError):
            inspect(derived_fixture, MANIFEST, RELEASE, [SOURCE], START, END, NOW,
                    derived=["10s","10s"])

    def test_missing_catalog_id_is_failure(self):
        self.assertEqual(self.run_report(instruments=["UNKNOWN"])["status"], "FAIL")


if __name__ == "__main__":
    unittest.main()
