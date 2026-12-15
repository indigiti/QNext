"""Exercise actual bundled Pine Worker and main engine in one browser."""
import functools
import http.server
import json
from pathlib import Path
import subprocess
import tempfile
import threading

from playwright.sync_api import sync_playwright


def main():
    workspace = Path(__file__).resolve().parents[1]
    with tempfile.TemporaryDirectory() as root:
        subprocess.run(
            ["node", "--input-type=module", "-e",
             "import {build} from 'vite';"
             "await build({configFile:false,base:'./',publicDir:false,"
             "build:{outDir:process.argv[1],emptyOutDir:true,"
             "rollupOptions:{input:'scripts/pine-live-fixture.html'}}});", root],
            cwd=workspace, check=True, timeout=90,
        )
        handler = functools.partial(http.server.SimpleHTTPRequestHandler, directory=root)
        server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), handler)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        try:
            with sync_playwright() as pw:
                browser = pw.chromium.launch()
                page = browser.new_page()
                page.goto(f"http://127.0.0.1:{server.server_port}/scripts/pine-live-fixture.html")
                page.wait_for_function("Boolean(window.__QNEXT_LIVE_FIXTURE__)", timeout=65000)
                result = page.evaluate("window.__QNEXT_LIVE_FIXTURE__")
                assert result["ok"], result
                assert result["checkpoints"] == ["initial", "forming-tail", "append",
                                                 "old-primary-correction", "idle-secondary-correction"], result
                print(json.dumps(result))
                browser.close()
        finally:
            server.shutdown()
            server.server_close()


if __name__ == "__main__":
    main()
