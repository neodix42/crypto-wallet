#!/usr/bin/python3
"""Private-display WebKitGTK geometry check against the current stylesheet.

Synthetic public markup follows WalletShell's viewport/card structure. This
checks browser layout, not a funded application or whole-desktop acceptance.
"""
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import time

ROOT = Path(__file__).resolve().parents[1]
CSS = ROOT / "internal/webui/frontend/src/styles.css"

CHECK = """
(async () => {
  const frames = () => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
  const main = document.querySelector('main'), card = main.firstElementChild;
  const first = card.firstElementChild, last = card.lastElementChild;
  const errors = [], rect = element => element.getBoundingClientRect();
  await frames();
  main.scrollTop = 0; await frames();
  const top = rect(first).top, mainTop = rect(main).top;
  if (top < mainTop) errors.push('page beginning above scroll viewport');
  if (main.scrollHeight <= main.clientHeight) errors.push('large page has no vertical overflow');
  if (getComputedStyle(main).overflowY !== 'auto') errors.push('vertical scrollbar unavailable');
  main.scrollTop = main.scrollHeight; await frames();
  if (rect(last).bottom > rect(main).bottom + 1) errors.push('last control unreachable');
  last.focus(); await frames();
  if (document.scrollingElement.scrollTop !== 0 || rect(document.querySelector('.wallet-shell')).top !== 0) errors.push('focus scrolled outer document');
  main.scrollTop = 0; await frames();
  if (rect(first).top < rect(main).top) errors.push('cannot return to page beginning');
  const result = {name: document.body.dataset.case, font: document.documentElement.dataset.fontSize,
    viewport:[innerWidth, innerHeight], mainHeight:main.clientHeight, scrollHeight:main.scrollHeight,
    top, mainTop, errors};
  document.title = JSON.stringify(result);
})().catch(error => { document.title = JSON.stringify({errors: [String(error)]}); });
"""


def worker():
    import gi
    gi.require_version("Gtk", "3.0")
    gi.require_version("WebKit2", "4.1")
    from gi.repository import GLib, Gtk, WebKit2
    context = WebKit2.WebContext.new_ephemeral()
    context.set_sandbox_enabled(False)
    webview = WebKit2.WebView.new_with_context(context)
    window = Gtk.Window()
    window.add(webview)
    window.set_default_size(1024, 720)
    window.show_all()
    cases = [(name, font, size) for name in ["exchange", "wallet", "settings", "addressbook", "welcome"]
             for font in [14, 18, 24] for size in [(1280, 720), (560, 420)]]
    rows = []
    stylesheet = CSS.read_text()
    if "--old-css" in sys.argv:
        stylesheet = subprocess.check_output(["git", "show", "HEAD:internal/webui/frontend/src/styles.css"], cwd=ROOT, text=True)

    def next_case():
        if not cases:
            print(json.dumps({"status": "PASS" if all(not row["errors"] for row in rows) else "FAIL", "cases": rows}), flush=True)
            Gtk.main_quit()
            return False
        name, font, size = cases.pop(0)
        window.resize(*size)
        main_class = "workspace welcome-workspace" if name == "welcome" else "workspace"
        card_class = "welcome-card" if name == "welcome" else "content-card"
        items = '<p class="node-label">Synthetic public row for scrolling.</p>' * 60
        markup = f'''<!doctype html><html data-font-size="{font}"><head><style>{stylesheet}</style></head>
          <body data-case="{name}"><div id="root"><div class="wallet-shell">
          <header class="app-header">CryptoWallet · public layout fixture</header>
          <nav class="tabs root-tabs"><button>Main wallet</button><button>Exchange</button></nav>
          <nav class="wallet-subtabs"><button>Wallet</button><button>Staking</button></nav>
          <main class="{main_class}"><div class="{card_class}"><h2 class="node-heading">Beginning of page</h2>
          {items}<button id="last-control">Last control</button></div></main>
          <footer class="status-bar">Status</footer></div></div><script>{CHECK}</script></body></html>'''
        GLib.timeout_add(80, lambda: (webview.load_html(markup, "about:blank"), False)[1])
        return False

    def title_changed(view, _):
        value = view.get_title() or ""
        if value.startswith('{'):
            rows.append(json.loads(value))
            GLib.idle_add(next_case)

    webview.connect("notify::title", title_changed)
    GLib.timeout_add_seconds(50, lambda: (print(json.dumps({"status": "TIMEOUT", "cases": rows}), flush=True), Gtk.main_quit(), False)[2])
    GLib.idle_add(next_case)
    Gtk.main()
    window.destroy()


def main():
    server = shutil.which("Xvfb") or str(ROOT / ".tools/xvfb/root/usr/bin/Xvfb")
    display = next((f":{index}" for index in range(180, 190)
                    if not Path(f"/tmp/.X11-unix/X{index}").exists()
                    and not Path(f"/tmp/.X{index}-lock").exists()), None)
    if display is None:
        raise RuntimeError("No free private display")
    env = dict(os.environ, DISPLAY=display, GDK_BACKEND="x11")
    for key in ["WAYLAND_DISPLAY", "XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS"]:
        env.pop(key, None)
    if ".tools/xvfb" in server:
        env["LD_LIBRARY_PATH"] = str(ROOT / ".tools/xvfb/root/usr/lib/x86_64-linux-gnu")
    with tempfile.TemporaryFile() as log:
        process = subprocess.Popen([server, display, "-screen", "0", "1440x900x24", "-nolisten", "tcp"], env=env, stdout=log, stderr=log)
        try:
            for _ in range(100):
                if Path("/tmp/.X11-unix/X" + display[1:]).exists():
                    break
                time.sleep(.05)
            output = subprocess.run(["/usr/bin/python3", str(Path(__file__)), "--worker"] + sys.argv[1:], env=env, cwd=ROOT,
                                    stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True, timeout=65)
            if output.returncode:
                raise RuntimeError(output.stderr[-3000:])
            report = json.loads(output.stdout.strip().splitlines()[-1])
            report["scope"] = __doc__
            stylesheet = subprocess.check_output(["git", "show", "HEAD:internal/webui/frontend/src/styles.css"], cwd=ROOT) if "--old-css" in sys.argv else CSS.read_bytes()
            report["stylesheetSHA256"] = hashlib.sha256(stylesheet).hexdigest()
            report["probeSHA256"] = hashlib.sha256(Path(__file__).read_bytes()).hexdigest()
            name = "workspace-scroll-before.json" if "--old-css" in sys.argv else "workspace-scroll-webkit.json"
            (ROOT / "reports" / name).write_text(json.dumps(report, indent=2) + "\n")
            print(json.dumps({"status": report["status"], "cases": len(report["cases"]), "failures": [row for row in report["cases"] if row["errors"]]}))
            return 0 if report["status"] == "PASS" else 1
        finally:
            process.terminate()
            process.wait(timeout=5)


if __name__ == "__main__":
    if "--worker" in sys.argv:
        worker()
    else:
        raise SystemExit(main())
