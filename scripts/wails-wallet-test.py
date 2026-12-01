#!/usr/bin/env python3
"""Uninstrumented Wails/WebKitGTK Go wallet acceptance on an isolated private X11 display.

Only newly generated disposable roots are used. Private pixels and OCR remain
in RAM; no phrase/password goes into logs, reports, files or process arguments.
The app runs without IP networking in its own test-only network namespace.
"""
import argparse
import ctypes as C
import hashlib
import importlib.util
import io
import json
import os
import pathlib
import re
import shutil
import signal
import subprocess
import tempfile
import time
from collections import Counter
from PIL import Image, ImageOps

ROOT = pathlib.Path(__file__).resolve().parents[1]
REPORTS = ROOT / "reports"
REPORTS.mkdir(exist_ok=True)
parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument("--binary", type=pathlib.Path, default=ROOT / "bin/cryptowallet")
parser.add_argument("--report-name", default="wails-wallet")
parser.add_argument("--instrumented", action="store_true")
mode = parser.add_mutually_exclusive_group()
mode.add_argument("--quick-import", action="store_true", help="Targeted public fixture import/restart check; omits generated-root address comparison")
mode.add_argument("--staking-only", action="store_true", help="Targeted actual NEAR Staking page check after disposable public-fixture import; no RPC server or transaction approval")
mode.add_argument("--tokens-only", action="store_true", help="Targeted actual Ethereum ETH/USDT/USDC presentation and selection after disposable public-fixture import; no RPC mock, import or payment")
mode.add_argument("--near-tokens-only", action="store_true", help="Actual offline NEAR native-asset table and token-contract import guards on a disposable public-fixture profile; no invented token balance or transaction")
mode.add_argument("--ton-only", action="store_true", help="Actual offline TON contract-status and deployment funding guards on a disposable public-fixture profile; no invented funding or deployment")
mode.add_argument("--history-layout-only", action="store_true", help="Actual offline transaction-table headers, header utility icons, Info/Refresh controls, Settings Networks RPC cancellation and acknowledged exchange selection on a disposable public profile; no credentials or funds")
mode.add_argument("--arbitrum-copy-only", action="store_true", help="Targeted repeated Arbitrum receive-copy diagnostics after disposable public-fixture import; no spending or public RPC")
mode.add_argument("--appearance-only", action="store_true", help="Targeted actual appearance persistence, Enter unlock and private Bybit credential layout; cancels custody confirmation without connecting")
mode.add_argument("--exchange-only", action="store_true", help="Actual disconnected Bybit compact balances on five steps, default-hidden network catalogue and explicit Load control, zero-balance filter, selectable-asset guards and amount validation; no credentials or funds")
mode.add_argument("--near-intents-only", action="store_true", help="Actual isolated Near intents header/navigation/owned form and lock checks; no successful provider response, quote or payment")
mode.add_argument("--automatic-swap-only", action="store_true", help="Focused actual disconnected Automatic Swap form, five manual steps, lazy inventory Load controls and recent swaps; existing deadlines, no credentials or funds")
mode.add_argument("--recovery-layout-only", action="store_true", help="Targeted actual 24-word authenticated backup, initial Copy phrase visibility and small-workarea layout after public-fixture import")
mode.add_argument("--main-row-copy-only", action="store_true", help="Targeted actual main-account Ethereum row icon and direct address copy using a public disposable phrase; no wallet opening, RPC service or payment")
mode.add_argument("--account-layout-only", action="store_true", help="Actual account/header/wallet-child-tab layout and recipient/amount validation on a disposable public profile; no funding, successful RPC response or approval")
mode.add_argument("--recovery-errors-only", action="store_true", help="Actual repeated/archived deterministic-account recovery and persistent full-reason error dialogs on a disposable public profile; no funds or successful RPC")
mode.add_argument("--clipboard-only", action="store_true", help="Actual row/wallet Copy icons, Receive QR dismissal and selected-address keyboard shortcuts on an owned X11 display using a disposable public fixture")
args = parser.parse_args()
if not re.fullmatch(r"[a-z0-9-]{1,80}",args.report_name):
    raise SystemExit("Report name must be a simple owned test name")
report = {"status": "RUNNING", "scope": __doc__, "producerSHA256": hashlib.sha256(pathlib.Path(__file__).read_bytes()).hexdigest(), "steps": [], "notRun": ["Separate physical machines", "Clean Ubuntu24/26 installed desktop matrix", "Wayland", "OS suspend/session lock", "Real funded sends", "Public RPC acceptance", "Live Bybit operations", "Independent security review"]}
report["instrumented"] = args.instrumented
if args.quick_import:
    report["scope"]="Targeted isolated WebKitGTK import/restart/Unlock check using the public abandon/about BIP39 fixture. This is not the full generated-root nine-wallet restore campaign."
    report["notRun"].append("Generated-root setup, backup and exact nine-wallet address comparison (quick mode)")
if args.staking_only:
    report["scope"]="Actual uninstrumented NEAR Wallet/Staking navigation after importing a public disposable BIP39 fixture into a fresh isolated profile. Full AstroStakers contract, whole-NEAR units, unknown observed state, real offline RPC failure and disabled Withdraw are checked through X11 pixels/OCR/input. No RPC response is mocked and no transaction is prepared, approved or sent."
    report["notRun"].extend(["Generated-root setup, backup and exact nine-wallet address comparison (staking-only mode)", "Funded stake/unstake/withdraw execution and public testnet acceptance"])
if args.tokens_only:
    report["scope"]="Targeted actual Ethereum ETH/USDT/USDC wallet presentation on an isolated display after importing the public disposable BIP39 fixture. Public pixels verify separate unknown balances, the complete USDT contract, decimals, explicit selection, whole-USDT Send units, the compact Max recipient guard, the unchanged owned receive address, encrypted address-book save/retry/validation feedback and recipient persistence after actual restart. No RPC response is mocked and no token is imported, transaction prepared, approved or sent. This partial mode is not full wallet/recovery acceptance."
    report["notRun"].extend(["Generated-root setup, backup, fresh-copy restore and all-nine-wallet comparison (tokens-only mode)", "Custom token metadata import and funded token execution (offline graphical mode)"])
if args.near_tokens_only:
    report["scope"]="Actual uninstrumented offline X11 NEAR wallet on a fresh public abandon/about fixture: native NEAR/24-decimal asset table, exact owned address/copy, compact Track new token popup, explicit cancellation, NEP-141 contract input, URL rejection without approval, real offline metadata-query failure without installing a token, whole-NEAR Send units and unchanged native staking. No RPC response, token balance, import success, registration or transaction is fabricated."
    report["notRun"].extend(["Generated-root setup, backup and all-nine-wallet restore comparison (near-tokens-only mode)", "Actual custom NEP-141 token import, observed token balance, registration and token-send GUI workflows (offline graphical mode)"])
if args.ton_only:
    report["scope"]="Actual uninstrumented offline X11 TON wallet on a fresh public abandon/about fixture: exact SDK-oracle subwallet42 address, honest unavailable contract state, refresh without private approval, no deployment control without verified funding, then explicit original-subwallet0/index0 recovery through its exact address confirmation, automatic selection and fresh native clipboard checks against the independent SDK oracle. Repeating recovery confirms the existing identity without a duplicate tab. No RPC response, positive balance, active/uninit state, prepared transaction or deployment is fabricated. Actual deployment byte/signature parity and execution are separate pinned TVM emulator tests."
    report["notRun"].extend(["Funded TON uninit/active graphical workflow and transaction approval", "TON public testnet deployment", "Generated-root all-wallet recovery campaign (targeted TON mode)"])
if args.history_layout_only:
    report["scope"]="Actual uninstrumented offline X11 history/layout/provider selection after importing the public abandon/about fixture: header-only Exchange/Address book/rightmost Settings icons above wallet tabs, left-side version, expanded content, seven transaction-table headers with honest failed-provider scope, collapsed History Info and Refresh icons, Settings Wallet/Networks/Appearance/Exchange navigation, scoped RPC dialog cancellation and acknowledged Bybit/Binance/KuCoin selection on both pages with disabled disconnected funding actions. No fabricated transaction, successful RPC response, API credential or exchange order."
    report["notRun"].extend(["Successful graphical transaction rows and external explorer opening", "Live Binance/KuCoin credentials, deposits, trades and withdrawals", "Full generated-root recovery campaign (targeted mode)"])
if args.arbitrum_copy_only:
    report["scope"]="Targeted repeated actual Arbitrum verified receive/copy on an isolated display after importing a public disposable BIP39 fixture; private windows remain excluded from public pixels and failure diagnostics contain only X11 window metadata. No payment, public RPC or complete wallet acceptance claim."
    report["notRun"].append("Generated-root setup, backup and exact nine-wallet address comparison (Arbitrum copy diagnostic mode)")
if args.appearance_only:
    report["scope"]="Targeted actual Light/18 px defaults, selected Settings tabs, Dark/24 px rendering and persistence after graceful restart, Enter-only unlock, and private two-field Bybit/footer layout. Disposable public fixture and API canaries only; custody confirmation is cancelled before encrypted credentials or any Bybit observation. No private pixels or values are retained."
    report["notRun"].append("Generated-root setup, backup and exact nine-wallet address comparison (appearance-only mode)")
if args.exchange_only:
    report["scope"]="Actual uninstrumented offline X11 Bybit wizard on a disposable public phrase: Swap shows only Unified balance headers, Withdraw shows only Funding balance headers, and Deposit plus both transfer steps show Funding/Unified headers. The network catalogue is absent by default; Deposit and Withdraw offer an explicit Load Bybit assets and networks control. Removed status gears, Deposit Max and selection instructions, a default-off zero-balance filter, compact Deposit/Move controls, Refresh balances above the Deposit balances table, no transfer/withdrawal asset dropdowns, Buy/Sell with unknown prices, invalid drafts and three scrolled wallet-return roundtrips are exercised. Authenticated positive holdings, refresh results, withdrawal rows including SLP, market listings, routes and execution remain NOT_RUN; no API credential, provider result, balance, route or payment is fabricated."
    report["notRun"].extend(["Authenticated exchange balances, transfers, orders and withdrawals", "Generated-root all-wallet recovery (targeted Exchange mode)"])
if args.automatic_swap_only:
    report["scope"]="Focused actual uninstrumented offline X11 Bybit Automatic Swap on a disposable public phrase: default five-step manual navigation, default-hidden assets/networks catalogue and owned explicit Load controls on Deposit/Withdraw, disconnected Recent swaps, owned source selectors, searchable Spot markets with explicit empty-catalogue state, independent Buy/Sell direction, original return-address field, decimal precision guards, inert disconnected Estimate and return to all five manual steps. Existing time bounds are unchanged. This focused mode omits the separate legacy draft/Buy/Sell matrix and three wallet-return roundtrips. No API credential, provider response, successful balance, quote or funds are fabricated."
    report["notRun"].extend(["Authenticated automatic swap quote, approval and funded execution", "Legacy full Exchange draft/Buy/Sell matrix and three wallet-return roundtrips (separate --exchange-only scope)", "Generated-root all-wallet recovery (targeted Automatic Swap mode)"])
if args.near_intents_only:
    report["scope"]="Actual uninstrumented offline X11 Near intents navigation on an isolated disposable public phrase: one exact top-right header button alongside Import, owned input/output wallet and asset controls, receiving/refund addresses, maximum slippage, repeated pointer/keyboard opening without duplicate pages or Exchange, root return, ordinary lock/unlock and public unavailable-read state. No provider success, quote, approval or payment is fabricated."
    report["notRun"].extend(["Live 1Click asset availability and funded cross-chain execution", "Generated-root all-wallet recovery (targeted Near intents mode)"])
if args.main_row_copy_only:
    report["scope"]="Targeted actual Ethereum main-account copy icon, measured public button geometry and direct native copying of the displayed public address using the disposable abandon/about phrase. The Copy icon must keep the account overview open, avoid wallet confirmation and copy the exact independent fixture address. Its separate QR icon opens the Go-owned address dialog; one Close action and Escape both dismiss without errors or clipboard changes. No RPC response, private phrase or transaction is mocked."
    report["notRun"].append("Generated-root setup, backup and exact nine-wallet address comparison (main-row-copy-only mode)")
if args.account_layout_only:
    report["scope"]="Actual uninstrumented offline X11 account/header layout on a public disposable phrase: no Account group dropdown, Balance label, header network count and ordered utility/Lock icons, table Refresh icon, child wallet tabs under distinct account groups, one-row wallet actions, inline network/decimal errors with aligned recipient-book and Amount/Max controls, wallet-scoped account creation, exact tab-name pointer/keyboard rename and archive confirmations, real encrypted-metadata restart, archived-index nonreuse, disconnected Exchange decimal/slippage validation, and Enter unlock. No provider balance, USD value, token import or payment is fabricated. Numeric valuation formatting and complete all-network validators are separately covered by Go/frontend tests."
if args.recovery_errors_only:
    report["scope"]="Actual uninstrumented offline X11 deterministic recovery on a disposable public phrase: repeat an existing range, reject an invalid range with a persistent operation/code/reason dialog, derive a missing group, rename/archive/recover it without changing its copied identity, cancel recovery without an error, and verify encrypted restart. No RPC response, user profile, positive balance, payment or deployment is fabricated."
    report["notRun"].extend(["Successful funded graphical fee/send validation", "Provider-priced dollar valuation in GUI", "Generated-root all-wallet recovery (targeted layout mode)"])
if args.clipboard_only:
    report["scope"]="Actual uninstrumented X11 Copy icons, QR Close/Escape dismissal and Ctrl+C/Ctrl+Shift+C/Ctrl+Insert for selected public addresses in the overview, wallet tab and verified Receive dialog. Every copy operation replaces a fresh public sentinel in an independent native clipboard client; opening/dismissing QR leaves its sentinel unchanged. No DOM/test bridge, private recovery words or transaction. Public disposable fixture only."
    report["notRun"].append("Generated-root setup, backup and all-nine-wallet restore comparison (clipboard-only mode)")
if args.recovery_layout_only:
    report["scope"]="Actual uninstrumented default 18px nine-wallet overview and authenticated 24-word backup on a disposable 1100px-high X11 display, including monitor clamping, initial Copy phrase visibility, wheel stability, static application icon and storage-location label. Public zero-entropy BIP39 fixture only; no RPC service or transaction."
    report["notRun"].append("Generated-root creation and independent fresh-copy restore (targeted 24-word layout mode)")
if args.instrumented:
    report["scope"] = "Instrumented Go statement-coverage run. " + report["scope"].replace("Uninstrumented", "Instrumented")
report_path = REPORTS / (args.report_name+".json")
app = xvfb = None
logs = []
password = "public-wails-wallet-password-79326"
different_password = "different-public-native-password-79326"
bybit_key = "PUBLIC_TEST_ONLY_APIKEY_92731"
bybit_secret = "PUBLIC_TEST_ONLY_SECRET_912735"
appearance = {"theme":"light", "fontSize":18}
recorded = None
wordlist_path=ROOT/"tests/oracles/bip39/english.txt"
wordlist_raw=wordlist_path.read_bytes()
if hashlib.sha256(wordlist_raw).hexdigest()!="2f5eed53a4727b4bf8880d8f3f199efc90e58503646d9ff8eff3a2ed3b24dbda":
    raise SystemExit("Pinned public BIP39 English wordlist fixture changed")
wordlist=wordlist_raw.splitlines()
word_indices={word:index for index,word in enumerate(wordlist)}

def valid_mnemonic(phrase):
    words=phrase.split()
    if len(words) not in (12,15,18,21,24) or any(word not in word_indices for word in words):return False
    number=0
    for word in words:number=(number<<11)|word_indices[word]
    checksum_bits=len(words)//3
    entropy=(number>>checksum_bits).to_bytes((len(words)*11-checksum_bits)//8,"big")
    return number&((1<<checksum_bits)-1)==hashlib.sha256(entropy).digest()[0]>>(8-checksum_bits)

def source_identity():
    digest = hashlib.sha256()
    paths = [pathlib.Path(__file__), ROOT / "tests/e2e/x11.py", ROOT / "tests/e2e/phrase.py", wordlist_path, ROOT / "go.mod", ROOT / "go.sum", ROOT / "tests/oracles/ton/fixtures.json", ROOT / "tests/oracles/ton/subwallet42-fixtures.json"]
    for directory in (ROOT / "internal", ROOT / "cmd/cryptowallet", ROOT / "third_party/wails"):
        paths.extend(path for path in directory.rglob("*") if path.is_file() and "node_modules" not in path.parts and path.suffix in (".go", ".c", ".h", ".tsx", ".ts", ".css", ".html", ".js", ".json", ".png", ".svg"))
    for path in sorted(set(paths)):
        digest.update(str(path.relative_to(ROOT)).encode() + b"\0")
        digest.update(hashlib.sha256(path.read_bytes()).digest())
    return digest.hexdigest()

report["sourceSHA256"] = source_identity()

def load(name, relative):
    spec = importlib.util.spec_from_file_location(name, ROOT / relative)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module

mod = load("native_wallet_x11", "tests/e2e/x11.py")
phrase_ui = load("native_wallet_phrase", "tests/e2e/phrase.py")
mod.X.XGrabServer.argtypes=[C.c_void_p]
mod.X.XUngrabServer.argtypes=[C.c_void_p]
mod.X.XSync.argtypes=[C.c_void_p,C.c_int]

class PrivateWindowVisible(RuntimeError):
    pass

def palette():
    if appearance["theme"] == "dark":
        return {"page":(16,19,25), "surface":(23,28,36), "chrome":(21,25,32), "input":(17,23,32), "primary":(185,229,208), "selected":(34,60,46), "selectedBorder":(82,113,94), "border":(52,60,74), "button":(34,41,51), "disabled":(28,34,43), "error":(242,197,189)}
    return {"page":(245,247,250), "surface":(255,255,255), "chrome":(237,241,246), "input":(255,255,255), "primary":(32,99,67), "selected":(228,240,233), "selectedBorder":(142,183,160), "border":(197,207,219), "button":(233,238,245), "disabled":(245,247,250), "error":(139,37,48)}

def masked_field_rectangles(picture, bounds, color):
    x,y,w,h=bounds
    borders=(palette()["border"],palette()["primary"])
    outlined=lambda xx,yy:any(max(abs(a-b) for a,b in zip(picture.getpixel((xx,yy)),wanted))<=3 for wanted in borders)
    # Dialog and input backgrounds can both be white. Require the full-width
    # entry's actual two borders; labels, blank gaps and footer surfaces cannot
    # masquerade as additional password inputs.
    rows=[yy for yy in range(y+10,y+h-75)
          if all(picture.getpixel((xx,yy))==color for xx in (x+60,x+w//2,x+w-60))
          and any(outlined(xx,yy) for xx in range(x+26,x+29))
          and any(outlined(xx,yy) for xx in range(x+w-29,x+w-26))]
    groups=[]
    for yy in rows:
        if not groups or yy!=groups[-1][-1]+1:groups.append([])
        groups[-1].append(yy)
    rectangles=[]
    for group in groups:
        if not 20<=len(group)<=80:continue
        center=(group[0]+group[-1])//2
        tops=[yy for yy in range(max(y,center-50),center-10) if outlined(x+w//2,yy)]
        bottoms=[yy for yy in range(center+10,min(y+h-75,center+51)) if outlined(x+w//2,yy)]
        if tops and bottoms and 20<=min(bottoms)-max(tops)+1<=80:
            rectangles.append((max(tops),min(bottoms)))
    return rectangles

def dialog_panel_bounds(picture,bounds):
    # Inspect only the owned application's pixels. The centered DOM dialog has
    # an opaque surface, a complete border and a dimmed backdrop. No pixels,
    # text or field values leave memory, including on an ambiguous layout.
    x,y,w,h=bounds
    if picture.mode!="RGB" or min(w,h)<150 or x<0 or y<0 or x+w>picture.width or y+h>picture.height:
        raise RuntimeError("Dialog capture exceeds the owned application bounds")
    colors=palette();center=x+w//2
    def near(xx,yy,color,tolerance=3):
        return max(abs(a-b) for a,b in zip(picture.getpixel((xx,yy)),color))<=tolerance
    dim=lambda color:tuple(round((a+b)/2) for a,b in zip(color,(8,16,24)))
    if not all(near(xx,y+8,dim(colors["chrome"])) for xx in (x+8,x+w-8)) or not near(x+8,y+h-8,dim(colors["surface"])):
        return None
    tops=[];bottoms=[]
    for yy in range(y+16,y+h-16):
        if not near(center,yy,colors["border"]):continue
        if near(center,yy+2,colors["surface"]) and not near(center,yy-2,colors["surface"]):tops.append(yy)
        if near(center,yy-2,colors["surface"]) and not near(center,yy+2,colors["surface"]):bottoms.append(yy)
    candidates=set()
    for top in tops:
        scan=top+16
        lefts=[xx for xx in range(x+16,center-150) if near(xx,scan,colors["border"]) and near(xx+2,scan,colors["surface"]) and not near(xx-2,scan,colors["surface"])]
        rights=[xx for xx in range(center+150,x+w-16) if near(xx,scan,colors["border"]) and near(xx-2,scan,colors["surface"]) and not near(xx+2,scan,colors["surface"])]
        for bottom in bottoms:
            if not 120<=bottom-top<h-32:continue
            for left in lefts:
                for right in rights:
                    if not 320<=right-left<min(w-32,1042) or abs(left+right-2*center)>2:continue
                    if all(near(xx,yy,colors["border"]) for xx in (left+16,center,right-16) for yy in (top,bottom)) and all(near(xx,yy,colors["border"]) for xx in (left,right) for yy in (top+16,(top+bottom)//2,bottom-16)):
                        candidates.add((left,top,right-left+1,bottom-top+1))
    if len(candidates)>1:raise RuntimeError("Application dialog frame was ambiguous")
    if not candidates:raise RuntimeError("Application dialog backdrop is visible without a complete frame")
    return next(iter(candidates))

def dialog_heading_matches(picture,bounds,prefix):
    # Heading OCR is exclusively in RAM. Match the requested complete title;
    # a different dialog cannot satisfy an action merely by sharing a word.
    x,y,w,h=bounds
    crop=picture.crop((x+18,y+10,x+w-18,y+min(185,h-50))).convert("L")
    if appearance["theme"]=="dark":crop=ImageOps.invert(crop)
    data=io.BytesIO();crop.resize((crop.width*2,crop.height*2),Image.Resampling.LANCZOS).save(data,format="PNG")
    raw=subprocess.check_output(["tesseract","stdin","stdout","--psm","6"],input=data.getvalue(),stderr=subprocess.DEVNULL).decode("utf-8")
    normalize=lambda value:re.sub(r"[^a-z0-9]+"," ",value.lower()).strip()
    actual,wanted=normalize(raw),normalize(prefix)
    return actual==wanted or actual.startswith(wanted+" ")

def owned_application_processes():
    if app is None or app.poll() is not None:raise RuntimeError("Owned application exited while its dialog was active")
    pending=[app.pid];seen=set()
    while pending:
        pid=pending.pop()
        if pid in seen:continue
        seen.add(pid)
        root=pathlib.Path('/proc')/str(pid)
        try:
            arguments=(root/'cmdline').read_bytes().split(b'\0')
            if any(value.startswith(b'--internal-prompt') for value in arguments):
                raise RuntimeError("Application created a removed separate prompt process")
            for thread in (root/'task').iterdir():
                try:pending.extend(int(value) for value in (thread/'children').read_text().split())
                except (FileNotFoundError,ProcessLookupError):pass
        except (FileNotFoundError,ProcessLookupError):
            if pid==app.pid:raise RuntimeError("Owned application disappeared during dialog ownership check")
    return sorted(seen)

class Desktop(mod.Desktop):
    def grab_server(self):
        depth=getattr(self,"_server_grab_depth",0)
        if depth==0:mod.X.XGrabServer(self.d)
        self._server_grab_depth=depth+1

    def ungrab_server(self):
        depth=getattr(self,"_server_grab_depth",0)
        if depth<1:raise RuntimeError("Owned X11 server guard was not held")
        self._server_grab_depth=depth-1
        if depth==1:
            mod.X.XUngrabServer(self.d)
            mod.X.XFlush(self.d)

    def windows(self):
        # A window can retire between XQueryTree and XGetWindowAttributes.
        # Freeze only this disposable server across the whole enumeration.
        # Calls nested under public classification/capture must not release
        # the outer guard before its pixel read.
        self.grab_server()
        try:
            mod.X.XSync(self.d,0)
            return super().windows()
        finally:
            self.ungrab_server()

    def park_pointer(self):
        # The owned server is 1600x1100; its bottom-right corner lies outside
        # the monitor-fitted 1440px-wide wallet and centered private prompts. Move only, without
        # clicking, focusing a window or inspecting any private pixels. This
        # retires WebKit's native public-hover tooltip before a slow prompt
        # finishes updating its backend-authored contents.
        mod.T.XTestFakeMotionEvent(self.d, -1, 1590, 1090, 0)
        mod.X.XFlush(self.d)
        time.sleep(.15)

    def window_metadata(self):
        # Failure-only metadata, never pixels, OCR, environment, arguments or
        # a process log. Freeze this owned X server while reading properties so
        # a retiring window cannot disappear between enumeration and lookup.
        def property(window, name):
            actual, format, count, remaining, data = C.c_ulong(), C.c_int(), C.c_ulong(), C.c_ulong(), C.c_void_p()
            atom = mod.X.XInternAtom(self.d, name.encode("ascii"), 0)
            status = mod.X.XGetWindowProperty(self.d, window, atom, 0, 64, 0, 0, C.byref(actual), C.byref(format), C.byref(count), C.byref(remaining), C.byref(data))
            try:
                if status != 0 or remaining.value or not data.value:
                    return None
                if format.value == 32 and count.value == 1:
                    return int(C.cast(data, C.POINTER(C.c_ulong))[0])
                if format.value == 8 and count.value <= 256:
                    return C.string_at(data, count.value).decode("ascii", errors="replace").split("\0")
                return None
            finally:
                if data.value:
                    mod.X.XFree(data)
        def window_type(window):
            atom = property(window, "_NET_WM_WINDOW_TYPE")
            if not isinstance(atom, int):
                return None
            mod.X.XGetAtomName.argtypes = [C.c_void_p, C.c_ulong]
            mod.X.XGetAtomName.restype = C.c_void_p
            name = mod.X.XGetAtomName(self.d, atom)
            try:
                return C.string_at(name).decode("ascii", errors="replace") if name else None
            finally:
                if name:
                    mod.X.XFree(name)
        def metadata(window, title):
            attributes = mod.WA()
            mod.X.XGetWindowAttributes(self.d, window, C.byref(attributes))
            return {"window": int(window), "title": title, "geometry": self.geometry(window),
                    "pid": property(window, "_NET_WM_PID"),
                    "transientFor": property(window, "WM_TRANSIENT_FOR"),
                    "class": property(window, "WM_CLASS"),
                    "windowType": window_type(window), "overrideRedirect": bool(attributes.override)}
        self.grab_server()
        try:
            mod.X.XSync(self.d, 0)
            return [metadata(window, title) for window, title in self.windows()]
        finally:
            self.ungrab_server()
    def wait(self, prefix, seconds=10):
        if prefix=="CryptoWallet" or prefix.startswith("CryptoWallet · "):
            found=super().wait(prefix,seconds)
            if not hasattr(self,"_application_window"):
                rows=self.window_metadata()
                row=next((row for row in rows if row['window']==found[0]),None)
                if row is None or not isinstance(row['pid'],int):raise RuntimeError("Application window lacks its numeric process identity")
                self._application_window,self._application_pid=found[0],row['pid']
            return found
        deadline=time.monotonic()+seconds
        while time.monotonic()<deadline:
            observed=self.dialog_capture()
            if observed:
                window,picture,bounds=observed
                if dialog_heading_matches(picture,bounds,prefix):
                    verify=getattr(self,"assert_dialog_owner",None)
                    identity=verify(window) if verify else {}
                    report.setdefault("inWindowDialogs",{})[prefix]={"window":int(window),"bounds":list(bounds),"sameApplicationWindow":True,**identity}
                    return window,prefix
            time.sleep(.1)
        raise RuntimeError("Expected in-window dialog heading did not appear: "+prefix)

    def assert_dialog_owner(self,window):
        rows=self.window_metadata()
        if len(rows)!=1 or rows[0]['window']!=window or window!=self._application_window or rows[0]['pid']!=self._application_pid:
            raise RuntimeError("Dialog did not remain inside the same application window and process")
        processes=owned_application_processes()
        if self._application_pid not in processes:raise RuntimeError("Dialog window is outside its owned application process tree")
        return {"pid":self._application_pid,"sameApplicationProcess":True,"topLevelWindows":1,"removedPromptProcessAbsent":True}

    def dialog_capture(self):
        self.grab_server()
        try:
            windows=self.windows()
            if len(windows)!=1 or not (windows[0][1]=="CryptoWallet" or windows[0][1].startswith("CryptoWallet · ")):
                return None
            window=windows[0][0]
            picture=self.image().convert("RGB")
            bounds=dialog_panel_bounds(picture,self.geometry(window))
            return (window,picture,bounds) if bounds else None
        finally:
            self.ungrab_server()

    def prompt_geometry(self,prefix):
        self.wait(prefix,30)
        observed=self.dialog_capture()
        if not observed or not dialog_heading_matches(observed[1],observed[2],prefix):
            raise RuntimeError("Application dialog changed before its bounded capture")
        return observed[2]

    def dialog_title(self,expected):
        observed=self.dialog_capture()
        return bool(observed and dialog_heading_matches(observed[1],observed[2],expected))
    def image(self):
        # Private image remains in memory, including during disposable phrase OCR.
        p = mod.X.XGetImage(self.d, self.root, 0, 0, 1600, 1100, 0xffffffff, 2)
        try:
            data = C.string_at(p.contents.data, p.contents.bytes_per_line * 1100)
            return Image.frombytes("RGB", (1600, 1100), data, "raw", "BGRX", p.contents.bytes_per_line, 1)
        finally:
            mod.X.XDestroyImage(p)
    def secret_window(self):
        # This is a test artifact guard, not an application restriction: never
        # retain ordinary screenshots while an in-window dialog may hold words.
        if any(title != "CryptoWallet" and not title.startswith("CryptoWallet · ") for _, title in self.windows()):return True
        return self.dialog_capture() is not None
    def accept(self, prefix):
        window,_=self.wait(prefix,30)
        self.focus(window)
        x,y=private_primary(prefix)
        report.setdefault("privateActionGeometry",[]).append({"title":prefix,"window":self.prompt_geometry(prefix),"point":[x,y]})
        self.click(x,y)
    def inputs(self, prefix, values):
        window,_=self.wait(prefix,30)
        self.focus(window)
        primary=private_primary(prefix)
        time.sleep(.2)
        x,y,w,h=self.prompt_geometry(prefix)
        picture=self.image().convert("RGB")
        rectangles=masked_field_rectangles(picture,(x,y,w,h),palette()["input"])
        centers=[(top+bottom)//2 for top,bottom in rectangles]
        if len(centers)!=len(values):
            colors=palette();probes=[]
            for offset in (26,27,28,w-29,w-28,w-27,w//2):
                matches=[yy-y for yy in range(y+10,y+h-75) if any(max(abs(a-b) for a,b in zip(picture.getpixel((x+offset,yy)),wanted))<=3 for wanted in (colors["border"],colors["primary"]))]
                groups=[]
                for yy in matches:
                    if not groups or yy!=groups[-1][-1]+1:groups.append([])
                    groups[-1].append(yy)
                probes.append({"offset":offset,"borderRuns":[[group[0],group[-1]] for group in groups]})
            report.setdefault("maskedInputFailure",[]).append({"title":prefix,"bounds":[x,y,w,h],"expected":len(values),"observed":len(centers),"borderProbes":probes})
            raise RuntimeError("Private masked input rectangles did not match expected field count: "+str(len(centers)))
        geometry={"title":prefix,"fieldCount":len(values),"window":[w,h],"centers":[yy-y for yy in centers],"heights":[bottom-top+1 for top,bottom in rectangles],"primary":[primary[0]-x,primary[1]-y],"typedBytes":[len(value.encode()) for value in values]}
        report.setdefault("privateInputGeometry",[]).append(geometry)
        # Click actual empty input rectangles, then type with XTest. Neither
        # clipboard nor a DOM/test bridge supplies any credential or phrase.
        for yy,value in zip(centers,values):
            self.click(x+140,yy)
            self.type(value)
            # WebKit acknowledges keyboard events across a process boundary.
            # Let the queued real key events drain before clicking another
            # input; GTK's old100ms pause could split a long phrase between
            # the mnemonic and optional-passphrase fields.
            time.sleep(.2+len(value)*.01)
        return geometry

def save():
    report_path.write_text(json.dumps(report, indent=2) + "\n")

def passed(name):
    report["steps"].append({"name": name, "status": "PASS"})
    print("PASS " + name, flush=True)
    save()

def stage(name):
    report["currentStep"]=name
    save()

def wait(predicate, seconds=45):
    deadline = time.monotonic() + seconds
    while time.monotonic() < deadline:
        if app is not None and app.poll() is not None:
            raise RuntimeError("Owned native wallet exited during acceptance")
        value = predicate()
        if value:
            return value
        time.sleep(.1)
    report["ownedWindowTitles"]=[title for _,title in desktop.windows()]
    raise RuntimeError("Wails wallet workflow exceeded bounded deadline")

def private_primary(prefix):
    # A native window title can appear before React has loaded its private
    # prompt. Wait for the enabled, filled footer action before typing or
    # accepting, rather than racing a blank/disabled loading view.
    for _ in range(120):
        window,_=desktop.wait(prefix,30);x,y,w,h=desktop.prompt_geometry(prefix)
        picture=desktop.image().crop((x,y+h-70,x+w,y+h)).convert("RGB")
        pixels=[]
        for yy in range(70):
            points=[xx for xx in range(w//2,w) if picture.getpixel((xx,yy))==palette()["primary"]]
            if len(points)>=50:pixels.append((yy,points))
        if len(pixels)>=15 and pixels[-1][0]-pixels[0][0]>=20:
            points=max(pixels,key=lambda row:len(row[1]))[1]
            return x+(points[0]+points[-1])//2,y+h-70+(pixels[0][0]+pixels[-1][0])//2
        time.sleep(.1)
    # Numeric color/geometry metadata reveals neither prompt content nor
    # private pixels and distinguishes an unrendered/disabled footer from a
    # presentation mismatch without retaining a screenshot or OCR payload.
    counts=Counter(picture.getpixel((xx,yy)) for xx in range(w) for yy in range(70))
    report.setdefault("privateFooterFailures",[]).append({"title":prefix,"window":[w,h],"expectedPrimary":list(palette()["primary"]),"commonColors":[[list(color),count] for color,count in counts.most_common(6)]})
    raise RuntimeError("Private prompt did not finish rendering its enabled footer action")

def public_rows(contrast=False, with_picture=False, with_geometry=False, ocr_scale=2):
    if ocr_scale not in (1,2):raise RuntimeError("Unexpected public OCR scale")
    # Make classification and pixel capture one X11 operation. An async Go
    # prompt cannot become visible between the allowlist check and image read.
    # This is only the owned private :18x test server; release it before OCR.
    desktop.grab_server()
    try:
        mod.X.XSync(desktop.d,0)
        if desktop.secret_window():
            raise PrivateWindowVisible("Refusing public OCR while a private dialog is open")
        geometry=None
        if with_geometry:
            windows=[window for window,title in desktop.windows() if title=="CryptoWallet" or title.startswith("CryptoWallet · ")]
            if len(windows)!=1:raise RuntimeError("Public wallet window was not unique during capture")
            geometry=desktop.geometry(windows[0])
        picture=desktop.image()
    finally:
        desktop.ungrab_server()
    captured=picture
    # In the Light theme, disabled controls have low-contrast gray text on
    # near-white surfaces. Preserve the immutable, guard-checked public
    # capture while making those actual glyphs legible to the OCR engine.
    if contrast and appearance["theme"]=="light":
        picture=ImageOps.grayscale(picture).point(lambda value:0 if value<210 else 255)
    data = io.BytesIO()
    picture.resize((picture.width*ocr_scale,picture.height*ocr_scale),Image.Resampling.LANCZOS).save(data, format="PNG")
    raw = subprocess.check_output(["tesseract", "stdin", "stdout", "--psm", "11", "tsv"], input=data.getvalue(), stderr=subprocess.DEVNULL)
    rows = []
    for line in raw.decode().splitlines()[1:]:
        fields = line.split("\t")
        if len(fields) == 12 and fields[11].strip():
            for position in (6,7,8,9):fields[position]=str(int(fields[position])//ocr_scale)
            rows.append(fields)
    if with_geometry:return rows,captured,geometry
    return (rows,captured) if with_picture else rows

def private_rows(prefix,with_picture=False):
    window,_=desktop.wait(prefix,30)
    desktop.focus(window)
    if with_picture:
        # Keep the exact owned dialog identity, pixels and OCR bounds together.
        # A later line decode may reuse this frame only in RAM; it never takes
        # a replacement picture or publishes any dialog image or OCR text.
        desktop.grab_server()
        try:
            observed=desktop.dialog_capture()
            if (not observed or observed[0]!=window
                or not dialog_heading_matches(observed[1],observed[2],prefix)):
                raise RuntimeError("Application dialog changed before its immutable OCR capture")
            desktop.assert_dialog_owner(window)
            _,captured,geometry=observed
        finally:desktop.ungrab_server()
        x,y,w,h=geometry
        picture=captured.crop((x,y,x+w,y+h)).convert("L")
    else:
        x,y,w,h=desktop.prompt_geometry(prefix)
        picture=desktop.image().crop((x,y,x+w,y+h)).convert("L")
    from PIL import ImageOps
    if appearance["theme"]=="dark":picture=ImageOps.invert(picture)
    data=io.BytesIO()
    picture.resize((w*3,h*3),Image.Resampling.LANCZOS).save(data,format="PNG")
    raw=subprocess.check_output(["tesseract","stdin","stdout","--psm","6","tsv"],input=data.getvalue(),stderr=subprocess.DEVNULL)
    rows=[]
    for line in raw.decode().splitlines()[1:]:
        fields=line.split("\t")
        if len(fields)==12 and fields[11].strip():
            for position in (6,7,8,9):fields[position]=str(int(fields[position])//3)
            rows.append(fields)
    return (rows,captured,geometry,window) if with_picture else rows

def observed_error_code(rows, expected_codes, operation, reason_fragments):
    # Decode only the code's measured row between its exact Code/Reason
    # labels. A matching word in the prose or another dialog cannot pass.
    labels={name:[row for row in rows if row[11]==name] for name in ("Code","Reason")}
    if any(len(values)!=1 for values in labels.values()):raise RuntimeError("Error dialog did not expose unique Code and Reason labels")
    code_label,reason_label=labels["Code"][0],labels["Reason"][0]
    top,bottom=int(code_label[7]),int(reason_label[7])
    if bottom<=top:raise RuntimeError("Error dialog details were not ordered")
    values=[row[11] for row in rows if int(row[6])>int(code_label[6])+int(code_label[8])+8 and top-4<=int(row[7])<bottom-4]
    normalized=lambda value:re.sub(r"[^A-Z0-9]","",value.upper())
    observed=normalized(" ".join(values))
    matches=[code for code in expected_codes if normalized(code)==observed]
    content=" ".join(" ".join(row[11] for row in rows).split()).lower()
    if len(matches)!=1 or operation.lower() not in content or any(fragment.lower() not in content for fragment in reason_fragments):
        raise RuntimeError("Error dialog did not show the expected complete operation, code and reason; OCR payload withheld")
    return matches[0]

def acknowledge_error(expected_codes, operation, reason_fragments=(), persistent=False):
    desktop.wait("Operation failed",45)
    code=observed_error_code(private_rows("Operation failed"),expected_codes,operation,reason_fragments)
    if persistent:
        # The info footer expires after seven seconds; operational errors must
        # still be acknowledged explicitly after that interval.
        time.sleep(7.2)
        if not desktop.dialog_title("Operation failed"):raise RuntimeError("Operational error auto-hid before acknowledgement")
        if observed_error_code(private_rows("Operation failed"),expected_codes,operation,reason_fragments)!=code:raise RuntimeError("Error identity changed while waiting for acknowledgement")
    desktop.accept("Operation failed")
    wait(lambda:not desktop.secret_window(),30)
    report.setdefault("operationalErrorDialogs",[]).append({"code":code,"operation":operation,"completeReasonObserved":True,"persistedPastInfoTimeout":persistent,"rawOCRRetained":False})
    return code

def wait_informational_cancellation(operation):
    def complete():
        if desktop.dialog_title("Operation failed"):
            # A brief empty gap after Reply is not completion: the backend can
            # still return a denial and open its error on the next UI turn.
            code=observed_error_code(private_rows("Operation failed"),("REQUEST_DENIED",),operation,("wallet rejected",))
            report["unexpectedCancellationError"]={"operation":operation,"code":code,"rawOCRRetained":False}
            raise RuntimeError("Explicit cancellation incorrectly opened an operational error dialog")
        return not desktop.secret_window() and public_status_contains("Request cancelled.")
    wait(complete,30)

def private_click(prefix, words):
    if (prefix,words) not in (("Back up recovery phrase","Copy phrase"),("Record recovery phrase","Copy phrase")):
        raise RuntimeError("Unexpected private control request")
    wanted=words.lower().split()
    for _ in range(8):
        rows=private_rows(prefix)
        for i,row in enumerate(rows):
            segment=rows[i:i+len(wanted)]
            if [r[11].lower().strip("·.,:") for r in segment]==wanted and all(r[1:5]==row[1:5] for r in segment):
                window,_=desktop.wait(prefix,30);x,y,_,_=desktop.prompt_geometry(prefix)
                desktop.click(x+int(row[6])+int(row[8])//2,y+int(row[7])+int(row[9])//2)
                return
        # At larger fonts the authenticated backup's explanatory text and
        # explicit Copy button extend below its numbered words. Scroll only
        # this known private body's owned window; its footer stays pinned.
        window,_=desktop.wait(prefix,30);x,y,w,h=desktop.prompt_geometry(prefix)
        mod.T.XTestFakeMotionEvent(desktop.d,-1,x+w-18,y+h//2,0)
        for _ in range(3):
            mod.T.XTestFakeButtonEvent(desktop.d,5,1,0)
            mod.T.XTestFakeButtonEvent(desktop.d,5,0,0)
        mod.X.XFlush(desktop.d)
        time.sleep(.2)
    raise RuntimeError("Private control could not be identified; no private OCR diagnostic retained")

def private_phrase_grid(picture,count):
    # Private geometry only: no OCR payload, word glyph or image is retained.
    # Derive each CSS grid edge independently before checking its actual
    # border/interior pixels; floored cell widths cannot accumulate here.
    if count not in (12,24):raise RuntimeError("Unexpected private grid word count")
    w,h=picture.size
    if picture.mode!="RGB" or w<560 or h<250:return []
    columns=4 if w>=760 else 3
    cell=(w-52-(columns-1)*8)/columns
    predicted=[(int(26+i*(cell+8)+.5),int(26+(i+1)*cell+i*8+.5)-1) for i in range(columns)]
    colors=palette()
    def near(x,y,color):return max(abs(a-b) for a,b in zip(picture.getpixel((x,y)),color))<8
    scans=[]
    for yy in range(90,h-75):
        boxes=[]
        for left,right in predicted:
            ls=[xx for xx in range(left-1,left+2) if near(xx,yy,colors["border"]) and near(xx+2,yy,colors["button"])]
            rs=[xx for xx in range(right-1,right+2) if near(xx,yy,colors["border"]) and near(xx-2,yy,colors["button"])]
            if len(ls)!=1 or len(rs)!=1 or abs(rs[0]-ls[0]+1-cell)>2:break
            boxes.append((ls[0],rs[0]))
        if len(boxes)==columns and all(7<=boxes[i+1][0]-boxes[i][1]-1<=9 for i in range(columns-1)):
            scans.append((yy,tuple(boxes)))
    groups=[]
    for scan in scans:
        if not groups or scan[0]!=groups[-1][-1][0]+1 or scan[1]!=groups[-1][-1][1]:groups.append([])
        groups[-1].append(scan)
    groups=[g for g in groups if 15<=len(g)<=60]
    if len(groups)!=(count+columns-1)//columns:return []
    centers=[(g[0][0]+g[-1][0])//2 for g in groups]
    steps=[b-a for a,b in zip(centers,centers[1:])]
    if max(map(len,groups))-min(map(len,groups))>2 or max(steps)-min(steps)>2:return []
    return [(left,center-15,right+1,center+15) for center,group in zip(centers,groups) for left,right in group[len(group)//2][1]]

def exact_phrase_cell(picture,cell,expected):
    # Expected words are compared in RAM only, never sent to OCR. Its optional
    # dictionary contains the complete pinned PUBLIC BIP39 list, not a phrase.
    if expected not in word_indices:return False
    left,top,right,bottom=cell
    if picture.mode!="RGB" or min(left,top)<0 or right>picture.width or bottom>picture.height or right-left<50 or bottom-top!=30:return False
    crop=picture.crop((left+34,top,right-7,bottom)).convert("L")
    if appearance["theme"]=="dark":crop=ImageOps.invert(crop)
    ink=crop.point(lambda value:255 if value<160 else 0).getbbox()
    if ink is None or ink[2]-ink[0]<5 or ink[3]-ink[1]<7:return False
    # Full-width, unpadded PSM7 can merge narrow glyphs (public fixture `ill`
    # becomes `bl`). Remove only empty margins, then decode independent modes.
    tight=crop.crop(ink)
    observations=[]
    deadline=time.monotonic()+40 # Original four ten-second decoder limits.
    def observe(scale,threshold,psm):
        image=tight.point(lambda value:0 if value<160 else 255) if threshold else tight
        image=ImageOps.expand(image.resize((image.width*scale,image.height*scale),Image.Resampling.LANCZOS),border=20,fill=255)
        data=io.BytesIO();image.save(data,format="PNG")
        remaining=deadline-time.monotonic()
        if remaining<=0:return None
        return subprocess.check_output(["tesseract","stdin","stdout","--psm",str(psm),"--user-words",str(wordlist_path),"-c","load_system_dawg=0","-c","load_freq_dawg=0","-c","tessedit_char_whitelist=abcdefghijklmnopqrstuvwxyz"],input=data.getvalue(),stderr=subprocess.DEVNULL,timeout=min(10,remaining)).strip()
    for scale,threshold,psm in ((4,False,7),(3,True,7),(4,True,8),(4,False,13)):
        value=observe(scale,threshold,psm)
        if value is None:return False
        if value in word_indices:observations.append(value)
    if len(observations)<2 and len(set(observations))<=1:
        # Enlarged glyph segmentation can yield only one dictionary reading
        # (the public `zoo` fixture). Decode the SAME immutable glyphs once at
        # native size. Retain every prior valid reading; neither the expected
        # word nor a checksum chooses, repairs or discards any observation.
        value=observe(1,False,7)
        if value is None:return False
        if value in word_indices:observations.append(value)
    # At least two independent observations must match; any competing valid
    # dictionary word is ambiguous and cannot be repaired using the checksum.
    return len(observations)>=2 and all(value==expected for value in observations)

def numbered_phrase(prefix="Record recovery phrase", count=12, expected=None):
    # Phrase pixels and OCR remain exclusively in RAM on the owned display.
    # Only ordinals and a word count may enter a failure report.
    if prefix not in ("Record recovery phrase","Back up recovery phrase") or count not in (12,24):
        raise RuntimeError("Unexpected private phrase view")
    if expected is None or len(expected.split())!=count or not valid_mnemonic(expected):
        raise RuntimeError("Disposable phrase requires independently checked copy or recorded words")
    wanted=expected.split()
    found={}
    for _ in range(2):
        rows=private_rows(prefix)
        raw=" ".join(r[11] for r in rows).encode()
        matches=re.findall(rb"\b(\d{1,2})[.),:]?\s+([a-z]+)\b",raw)
        indices=[int(i) for i,_ in matches]
        found={int(i):word for i,word in matches} if len(indices)==len(set(indices)) else {}
        if set(found)==set(range(1,count+1)) and all(found[i]==wanted[i-1] for i in range(1,count+1)):return expected
        time.sleep(.2)
    window,_=desktop.wait(prefix,30)
    x,y,w,h=desktop.prompt_geometry(prefix)
    picture=desktop.image().crop((x,y,x+w,y+h)).convert("RGB")
    cells=private_phrase_grid(picture,count)
    matched=0
    for index,(left,top,right,bottom) in enumerate(cells,1):
        if found.get(index)==wanted[index-1] or exact_phrase_cell(picture,(left,top,right,bottom),wanted[index-1]):matched+=1
    if len(cells)==count and matched==count:
        report.setdefault("privatePhraseObservation",[]).append({"count":count,"matchedCells":matched,"copyOrRecordedWordsMatchDisplay":True,"privateWordsOrPixelsRetained":False})
        return expected
    raise RuntimeError("Disposable private phrase OCR incomplete: "+str(len(found))+" ordinals; "+str(len(cells)//(4 if w>=760 else 3))+" grid rows; "+str(matched)+" matched cells; no words or pixels retained")

def record_phrase():
    deadline=time.monotonic()+30
    while time.monotonic()<deadline:
        if desktop.dialog_title("Record recovery phrase"):break
        if not desktop.secret_window():
            visible=text()
            for marker in ("Use an app password","The passwords did not match","Request cancelled","Request failed or is unavailable"):
                if marker in visible:
                    report["creationPublicResultCategory"]=marker
                    raise RuntimeError("Creation did not reach generated phrase; fixed public error category recorded")
        time.sleep(.1)
    sentinel=reset_public_clipboard()
    private_click("Record recovery phrase","Copy phrase")
    def copied_phrase():
        value=clipboard()
        raw=value.encode()
        return raw if value!=sentinel and len(raw.split())==12 and valid_mnemonic(raw) else None
    copied=wait(copied_phrase)
    phrase=numbered_phrase(expected=copied)
    desktop.accept("Record recovery phrase")
    desktop.wait("Confirm recovery phrase",30)
    words=phrase.split()
    desktop.inputs("Confirm recovery phrase",[words[i].decode("ascii") for i in (1,5,11)])
    desktop.accept("Confirm recovery phrase")
    return phrase

def selected_phrase_word_copy(expected,prefix="Back up recovery phrase"):
    # Exercise ordinary text selection on the disposable generated/public
    # fixture without retaining its text, image or clipboard contents.
    window,_=desktop.wait(prefix,30)
    x,y,w,h=desktop.prompt_geometry(prefix)
    picture=desktop.image().crop((x,y,x+w,y+h)).convert("RGB")
    cells=private_phrase_grid(picture,len(expected.split()))
    if len(cells)!=len(expected.split()):raise RuntimeError("Numbered phrase selection lacks its complete observed grid")
    left,top,_,bottom=cells[0]
    desktop.focus(window)
    desktop.click(x+left+45,y+(top+bottom)//2);desktop.click(x+left+45,y+(top+bottom)//2)
    del picture,cells
    for shortcut in ("Ctrl+C","Ctrl+Shift+C","Ctrl+Insert"):
        reset_public_clipboard()
        native_copy_shortcut(shortcut)
        wait(lambda:clipboard().encode()==expected.split()[0],10)
    report.setdefault("phraseSelection",[]).append({"dialog":prefix,"wordIndex":1,"shortcuts":3,"matchesDisplayedWord":True,"privatePixelsRetained":False})

def text():
    return " ".join(r[11] for r in public_rows())

def click_primary_public(heading):
    # Creation, Unlock and disconnected Bybit settings each have exactly one
    # filled primary button on their verified public page. These actions only
    # open a private input, never authorize or submit a funds operation.
    # Identify the rectangle independently of OCR contrast, then require the
    # exact next private prompt and workflow state.
    if heading not in text():
        raise RuntimeError("Expected locked public page missing before primary action")
    desktop.grab_server()
    try:
        mod.X.XSync(desktop.d,0)
        if desktop.secret_window():raise PrivateWindowVisible("Private dialog unexpectedly open during setup action")
        picture=desktop.image().convert("RGB")
    finally:
        desktop.ungrab_server()
    candidates=[]
    for yy in range(145,picture.height-50):
        points=[xx for xx in range(picture.width) if picture.getpixel((xx,yy))==palette()["primary"]]
        if len(points)>=45:candidates.append((yy,points))
    groups=[]
    for row in candidates:
        if not groups or row[0]-groups[-1][-1][0]>20:groups.append([])
        groups[-1].append(row)
    groups=[group for group in groups if len(group)>=20]
    if len(groups)!=1:
        picture.save(REPORTS/"wails-initial-public.png")
        raise RuntimeError("Locked public primary control was not uniquely identified: "+str(len(groups))+" candidate rectangles")
    group=groups[0];points=max(group,key=lambda row:len(row[1]))[1]
    desktop.click((points[0]+points[-1])//2,group[len(group)//2][0])

def click(words, top=False, last=False, button=1):
    if words in ("Copy address","Receive QR") or top and words in ("Settings","Exchange","Address book","Lock wallet"):
        return click_public_icon(words)
    if top and (words=="Main wallet" or re.fullmatch(r"Imported [1-9][0-9]*",words)):
        return click_public_tab(words,"root",button)
    if top and re.fullmatch(r"Account (?:0|[1-9][0-9]*)",words):
        return click_public_tab(words,"group",button)
    wanted = [w.lower() for w in words.split()]
    for attempt in range(12):
        rows = public_rows()
        matches = []
        for i, row in enumerate(rows):
            segment = rows[i:i+len(wanted)]
            actual = [r[11].lower().strip("·.,:") for r in segment]
            if actual != wanted or not all(r[1:5] == row[1:5] for r in segment):
                continue
            main_x, main_y, main_w, main_h = desktop.geometry(desktop.wait("CryptoWallet")[0])
            if words in ("Ethereum","Base","HyperEVM","HyperCore","NEAR","Aptos","Arbitrum","TON","Bitcoin"):
                xx,yy,width,height=(int(row[index]) for index in (6,7,8,9))
                # Network navigation belongs to an owned wallet row or tab.
                # The Near token in the Near intents header is another action.
                if not main_x<xx<xx+width<main_x+main_w or not main_y+77<yy<yy+height<main_y+main_h-31:continue
            if top and int(row[7]) > main_y + 260:
                continue
            matches.append(row)
        if matches:
            row = matches[-1] if last else matches[0]
            desktop.focus(desktop.wait("CryptoWallet")[0])
            clicked_at=time.monotonic()
            desktop.click(int(row[6])+int(row[8])//2, int(row[7])+int(row[9])//2, button=button)
            time.sleep(.25)
            return clicked_at
        if not top and words in ("Ethereum","Base","HyperEVM","HyperCore","NEAR","Aptos","Arbitrum","TON","Bitcoin") and attempt in (2,5,8):
            if desktop.secret_window():raise PrivateWindowVisible("Refusing public scrolling while a private prompt is visible")
            x,y,w,h=desktop.geometry(desktop.wait("CryptoWallet")[0])
            mod.T.XTestFakeMotionEvent(desktop.d,-1,x+w-22,y+h//2,0)
            for _ in range(4):
                mod.T.XTestFakeButtonEvent(desktop.d,5,1,0);mod.T.XTestFakeButtonEvent(desktop.d,5,0,0)
            mod.X.XFlush(desktop.d);time.sleep(.2)
        time.sleep(.15)
    raise RuntimeError("Public native control not found: " + words)

def account_overview_headers(rows):
    # Require every current Go-authored column on one ordered baseline. Neither
    # a wallet address label nor a token table identifies the account overview.
    matches=[]
    for network in address_phrase_bounds("Network",rows):
        for native in address_phrase_bounds("Native balance",rows):
            for usd in address_phrase_bounds("In USD",rows):
                for receive in address_phrase_bounds("Receive address",rows):
                    boxes=(network,native,usd,receive)
                    if (all(left[2]<right[0] for left,right in zip(boxes,boxes[1:]))
                        and max(box[3] for box in boxes)-min(box[1] for box in boxes)<=36):
                        matches.append(boxes)
    return matches

def account_overview_visible(rows=None):
    return len(account_overview_headers(public_rows() if rows is None else rows))==1

def wallet_page_visible(rows=None):
    rows=public_rows() if rows is None else rows
    return not account_overview_visible(rows) and public_words_position("Receive address",rows) is not None

def public_icon_rectangles(picture,region,disabled=False):
    # Locate complete rendered icon buttons from their own four borders and
    # fill. No expected result, browser state or distance from a window edge
    # supplies a click point. Larger text buttons and partial controls fail.
    left,top,right,bottom=region
    if picture.mode!="RGB" or min(left,top)<0 or right>picture.width or bottom>picture.height or right<=left or bottom<=top:
        raise RuntimeError("Icon search exceeds the owned public capture")
    colors=palette()
    borders=(tuple(round(.45*a+.55*b) for a,b in zip(colors["border"],colors["surface"])),) if disabled else (colors["border"],colors["primary"],colors["selectedBorder"])
    fills=(colors["disabled"],) if disabled else (colors["button"],colors["selected"],colors["primary"],colors["surface"])
    near=lambda xx,yy,wanted:max(abs(a-b) for a,b in zip(picture.getpixel((xx,yy)),wanted))<=3
    outlined=lambda xx,yy:any(near(xx,yy,color) for color in borders)
    found=set()
    for yy in range(top,bottom-25):
        runs=[]
        for xx in range(left,right):
            if outlined(xx,yy):
                if not runs or xx!=runs[-1][-1]+1:runs.append([])
                runs[-1].append(xx)
        for run in runs:
            if not 16<=len(run)<=64:continue
            cx=(run[0]+run[-1])//2
            for lower in range(yy+25,min(bottom,yy+66)):
                if not all(outlined(cx+dx,lower) for dx in (-6,0,6)):continue
                cy=(yy+lower)//2
                edges=[]
                for xx in range(max(left,cx-35),min(right,cx+36)):
                    if all(outlined(xx,cy+dy) for dy in (-6,0,6)):edges.append(xx)
                ls=[xx for xx in edges if 12<=cx-xx<=33]
                rs=[xx for xx in edges if 12<=xx-cx<=33]
                for l in ls:
                    for r in rs:
                        if not 26<=r-l<=64 or abs(l+r-2*cx)>2:continue
                        # Adjacent address fields/buttons can supply unrelated
                        # vertical borders around this center. Both horizontal
                        # edges must span this candidate's own rounded corners.
                        if not all(outlined(xx,py) for xx in (l+8,cx,r-8) for py in (yy,lower)):continue
                        samples=((l+6,yy+6),(r-6,yy+6),(l+6,lower-6),(r-6,lower-6))
                        if any(all(near(xx,py,color) for xx,py in samples) for color in fills):
                            found.add((l,yy,r,lower))
    # Rounded antialiased outlines can produce adjacent candidates. A valid
    # control must still have one center, with at most a two-pixel variation.
    groups=[]
    for rect in sorted(found):
        point=((rect[0]+rect[2])//2,(rect[1]+rect[3])//2)
        for group in groups:
            old=group[0]
            if abs(point[0]-(old[0]+old[2])//2)<=2 and abs(point[1]-(old[1]+old[3])//2)<=2:
                group.append(rect);break
        else:groups.append([rect])
    return [max(group,key=lambda r:(r[2]-r[0])*(r[3]-r[1])) for group in groups]

def address_action_pair(rectangles):
    # The trusted source renders Copy first and QR second. Both complete
    # button rectangles, their gap and their shared baseline must be observed;
    # a lone/rightmost icon can never authorize a Copy click.
    controls=sorted(rectangles,key=lambda rect:rect[0])
    if len(controls)!=2:
        raise RuntimeError("Address Copy/QR icons were not uniquely identified as one complete pair")
    left,right=controls
    if not (4<=right[0]-left[2]<=24 and abs((left[1]+left[3])//2-(right[1]+right[3])//2)<=8
            and abs((left[3]-left[1])-(right[3]-right[1]))<=8):
        raise RuntimeError("Address Copy/QR icons were not uniquely identified on one baseline")
    return controls

def address_icon_target(rows,picture,geometry,action="copy"):
    if action not in ("copy","qr"):raise RuntimeError("Unknown address icon action")
    x,y,w,h=geometry
    labels=address_phrase_bounds("Receive address",rows)
    labels=[box for box in labels if x<box[0]<box[2]<x+w and y<box[1]<box[3]<y+h]
    matches=[]
    for label in labels:
        cy=(label[1]+label[3])//2
        region=(x+12,max(y,cy-36),x+w-8,min(y+h,cy+37))
        enabled=public_icon_rectangles(picture,region)
        disabled=public_icon_rectangles(picture,region,disabled=True)
        controls={((rect[0]+rect[2])//2,(rect[1]+rect[3])//2):rect for rect in enabled+disabled}
        aligned=[rect for rect in controls.values() if rect[0]>label[2] and abs((rect[1]+rect[3])//2-cy)<=12]
        if len(aligned)==2:
            try:pair=address_action_pair(aligned)
            except RuntimeError:
                if "report" in globals():
                    failure={"window":list(geometry),"label":list(label),"aligned":[list(rect) for rect in aligned],"enabled":[list(rect) for rect in enabled],"disabled":[list(rect) for rect in disabled],"action":action}
                    report["addressIconPairFailure"]=failure
                    if "REPORTS" in globals() and "args" in globals():
                        # This helper is used only on atomic-guarded public
                        # wallet captures, never private prompt images.
                        bounds=(x,max(y,label[1]-40),x+w,min(y+h,label[3]+60))
                        path=REPORTS/(args.report_name+"-public-address-row-failure.png")
                        picture.crop(bounds).save(path)
                        failure.update(artifact=path.name,sha256=hashlib.sha256(path.read_bytes()).hexdigest(),publicCrop=list(bounds))
                raise
            chosen=pair[0 if action=="copy" else 1]
            if chosen in enabled and chosen not in disabled:matches.append(chosen)
    if len(matches)!=1:
        raise RuntimeError("Receive address label and Copy/QR icons were not uniquely identified by their rendered rectangles")
    rect=matches[0]
    return ((rect[0]+rect[2])//2,(rect[1]+rect[3])//2),rect

def utility_icon_targets(rows,picture,geometry):
    x,y,w,h=geometry
    brand=[row for row in rows if row[11]=="CryptoWallet" and y<int(row[7])<y+77]
    if len(brand)!=1:raise RuntimeError("Public application header was not uniquely visible")
    center=int(brand[0][7])+int(brand[0][9])//2
    controls=public_icon_rectangles(picture,(x+w//2,max(y,center-36),x+w-8,min(y+h,center+37)))
    controls=sorted((r for r in controls if abs((r[1]+r[3])//2-center)<=12),key=lambda r:r[0])
    if len(controls)!=4:raise RuntimeError("Header did not have exactly four complete utility icons")
    return dict(zip(("Exchange","Address book","Lock wallet","Settings"),controls))

def click_public_icon(label):
    if label not in ("Copy address","Receive QR","Exchange","Address book","Lock wallet","Settings"):
        raise RuntimeError("Unknown public icon action")
    rows,picture,geometry=public_rows(with_picture=True,with_geometry=True)
    if label in ("Copy address","Receive QR"):point,_=address_icon_target(rows,picture,geometry,"qr" if label=="Receive QR" else "copy")
    else:
        rect=utility_icon_targets(rows,picture,geometry)[label]
        point=((rect[0]+rect[2])//2,(rect[1]+rect[3])//2)
    if desktop.secret_window():raise PrivateWindowVisible("Unexpected dialog before public icon input")
    window,_=desktop.wait("CryptoWallet")
    if desktop.geometry(window)!=geometry:raise RuntimeError("Public icon window moved before input")
    desktop.focus(window)
    clicked_at=time.monotonic();desktop.click(*point);desktop.park_pointer();time.sleep(.25)
    return clicked_at

def clipboard(public_sentinel=None,selection_name="CLIPBOARD"):
    # Independent OS selection client on this owned display, not an app API.
    gtk = C.CDLL("libgtk-3.so.0")
    gdk = C.CDLL("libgdk-3.so.0")
    glib = C.CDLL("libglib-2.0.so.0")
    gtk.gtk_init_check.argtypes = [C.c_void_p, C.c_void_p]
    gtk.gtk_init_check.restype = C.c_int
    gdk.gdk_atom_intern_static_string.argtypes = [C.c_char_p]
    gdk.gdk_atom_intern_static_string.restype = C.c_void_p
    gtk.gtk_clipboard_get.argtypes = [C.c_void_p]
    gtk.gtk_clipboard_get.restype = C.c_void_p
    gtk.gtk_clipboard_wait_for_text.argtypes = [C.c_void_p]
    gtk.gtk_clipboard_wait_for_text.restype = C.c_void_p
    glib.g_free.argtypes = [C.c_void_p]
    if not gtk.gtk_init_check(None, None):
        raise RuntimeError("Private test clipboard client unavailable")
    if selection_name not in ("CLIPBOARD","PRIMARY"):
        raise RuntimeError("Unexpected owned test selection request")
    selection = gtk.gtk_clipboard_get(gdk.gdk_atom_intern_static_string(selection_name.encode("ascii")))
    if public_sentinel is not None:
        if not re.fullmatch(r"cryptowallet-public-test-sentinel-[0-9]+", public_sentinel) and public_sentinel not in (password,different_password):
            raise RuntimeError("Only a public sentinel or fixed disposable password fixture may enter the owned clipboard")
        gtk.gtk_clipboard_set_text.argtypes = [C.c_void_p, C.c_char_p, C.c_int]
        gtk.gtk_clipboard_set_text(selection, public_sentinel.encode("ascii"), -1)
    p = gtk.gtk_clipboard_wait_for_text(selection)
    if not p:
        return ""
    result = C.string_at(p).decode()
    glib.g_free(p)
    return result

def serve_owned_clipboard(seconds=1):
    # gtk_clipboard_set_text makes this independent test process the owner.
    # Serve its native selection requests while WebKit completes a real paste;
    # immediately pressing Enter would otherwise submit before data arrives.
    glib=C.CDLL("libglib-2.0.so.0")
    glib.g_main_context_iteration.argtypes=[C.c_void_p,C.c_int]
    glib.g_main_context_iteration.restype=C.c_int
    deadline=time.monotonic()+seconds
    while time.monotonic()<deadline:
        glib.g_main_context_iteration(None,0)
        time.sleep(.01)

def stop():
    global app
    if app is not None and app.poll() is None:
        os.killpg(app.pid, signal.SIGTERM)
        try:
            app.wait(timeout=10)
        except subprocess.TimeoutExpired:
            os.killpg(app.pid, signal.SIGKILL)
            app.wait(timeout=5)
    app = None

def close_gracefully():
    # Deliver the same WM_DELETE_WINDOW message as an ordinary window manager.
    # Killing a hung app is cleanup and must never count as a passing close.
    global app
    class Data(C.Union):
        _fields_=[("b",C.c_char*20),("s",C.c_short*10),("l",C.c_long*5)]
    class Client(C.Structure):
        _fields_=[("type",C.c_int),("serial",C.c_ulong),("send_event",C.c_int),("display",C.c_void_p),("window",C.c_ulong),("message_type",C.c_ulong),("format",C.c_int),("data",Data)]
    class XEvent(C.Union):
        _fields_=[("client",Client),("padding",C.c_long*24)]
    mod.X.XSendEvent.argtypes=[C.c_void_p,C.c_ulong,C.c_int,C.c_long,C.POINTER(XEvent)]
    window,_=desktop.wait("CryptoWallet",10)
    event=XEvent();event.client.type=33;event.client.send_event=1;event.client.display=desktop.d;event.client.window=window
    event.client.message_type=mod.X.XInternAtom(desktop.d,b"WM_PROTOCOLS",0);event.client.format=32
    event.client.data.l[0]=mod.X.XInternAtom(desktop.d,b"WM_DELETE_WINDOW",0)
    if not mod.X.XSendEvent(desktop.d,window,0,0,C.byref(event)):raise RuntimeError("Owned window close request could not be delivered")
    mod.X.XFlush(desktop.d)
    try:
        code=app.wait(timeout=10)
    except subprocess.TimeoutExpired:
        raise RuntimeError("Native window close failed to exit gracefully within ten seconds")
    if code!=0:raise RuntimeError("Native window close returned a failure status")
    app=None

def launch(installation, home):
    global app
    for name in ("_application_window","_application_pid"):
        if hasattr(desktop,name):delattr(desktop,name)
    env = dict(base_environment, HOME=str(home), XDG_CONFIG_HOME=str(home / "config"))
    home.mkdir(mode=0o700, exist_ok=True)
    log = tempfile.TemporaryFile()
    logs.append(log)
    command=["unshare","--user","--map-current-user","--keep-caps","--net","--mount","/bin/sh","-c",'mount --make-rprivate / && mount --bind "$1" /etc/hosts && exec setpriv --bounding-set=-all --inh-caps=-all --ambient-caps=-all "$2"',"cryptowallet-owned-test",str(hosts_fixture),str(installation/"cryptowallet")]
    app = subprocess.Popen(command, env=env, stdout=log, stderr=log, start_new_session=True)
    if args.instrumented:
        report.setdefault("processIDs", []).append(app.pid)
    report["currentStep"]="Wait for initial Wails public window"
    window,_=desktop.wait("CryptoWallet", 30)
    # GTK maps before its final monitor-fit allocation/centering callback.
    # Wait for contained numeric bounds before any public or dialog pixels.
    deadline=time.monotonic()+30
    while time.monotonic()<deadline:
        x,y,w,h=desktop.geometry(window)
        if x>=0 and y>=0 and x+w<=1600 and y+h<=1100:break
        time.sleep(.1)
    else:raise RuntimeError("Initial application geometry never fit the owned display")
    report["currentStep"]="Wait for initial Wails public wallet state"
    wait(lambda: "Create your app password" in text() or "Your encrypted wallet is on this device" in text())
    verify_window_icon()

def receive_dialog_state(windows):
    # Active dialogs live inside the main Wails window. Unexpected extra
    # native windows, including obsolete prompt titles, still block public
    # OCR and direct-copy acceptance rather than being treated as wallet UI.
    private = [title for _, title in windows if title != "CryptoWallet" and not title.startswith("CryptoWallet · ")]
    if not private:
        capture=getattr(desktop,"dialog_capture",None)
        observed=capture() if capture else None
        if observed:
            return "ready" if dialog_heading_matches(observed[1],observed[2],"Verify receive address") else "starting"
        return "absent"
    if len(private) != 1:
        raise RuntimeError("Unexpected native dialog during public address copy")
    if private[0] == "Verify receive address":
        return "ready"
    if private[0] == "cryptowallet":
        return "starting"
    raise RuntimeError("Unexpected native dialog during public address copy")

def reset_public_clipboard():
    sentinel="cryptowallet-public-test-sentinel-"+str(time.monotonic_ns())
    if clipboard(sentinel)!=sentinel:
        raise RuntimeError("Owned test clipboard did not acknowledge its fresh public sentinel")
    return sentinel

def public_copy_feedback(sentinel,timing=None):
    if desktop.secret_window():
        raise PrivateWindowVisible("Unexpected private window during direct address copy")
    value=clipboard()
    if not value or value==sentinel:return None
    observed_at=time.monotonic()
    if timing is not None and "nativeClipboardObservedSeconds" not in timing:
        # This upper bound ends at the independent native selection read,
        # before expensive status OCR. Existing input-settle and window-guard
        # overhead is included; there is deliberately no performance cutoff.
        timing["nativeClipboardObservedSeconds"]=round(observed_at-timing["clickedAt"],4)
    visible=text()
    if timing is not None:
        timing["feedbackReadSeconds"]=round(time.monotonic()-observed_at,4)
    if "waiting for wallet confirmation" in visible.lower():
        raise RuntimeError("Direct address copy incorrectly entered wallet confirmation")
    if "Address copied." not in visible:return None
    if timing is not None:timing["walletConfirmationAbsent"]=True
    return value

def request_receive_copy(seconds=30):
    # Copying the displayed public value has no wallet request or approval. A new nonaddress
    # sentinel prevents a stale address or status from satisfying this check.
    sentinel=reset_public_clipboard()
    deadline=time.monotonic()+seconds
    requested=False
    timing=None
    next_click=0
    while time.monotonic()<deadline:
        if receive_dialog_state(desktop.windows())!="absent":
            raise RuntimeError("Unexpected native dialog during direct address copy")
        if requested:
            value=public_copy_feedback(sentinel,timing)
            if value:
                report.setdefault("addressCopyTiming",[]).append({key:value for key,value in timing.items() if key!="clickedAt"})
                return value
        if time.monotonic()>=next_click:
            clicked_at=click("Copy address")
            timing={"context":"wallet-address-button","clickedAt":clicked_at,"measurement":"native clipboard observation upper bound before status OCR; input settling and window guard included"}
            requested=True
            desktop.park_pointer()
            next_click=time.monotonic()+.75
        time.sleep(.05)
    raise RuntimeError("Direct address copy did not acknowledge a fresh clipboard write within its bounded deadline")

def main_row_copy_target(rows,picture,geometry,action="copy"):
    # Bind the point to the actual Ethereum row and complete rendered button,
    # not a distance from the application window's unrelated outer edge.
    window,_=desktop.wait("CryptoWallet")
    if desktop.geometry(window)!=geometry:raise RuntimeError("Main-row wallet geometry changed after public capture")
    x,y,w,h=geometry
    if x<0 or y<0 or x+w>picture.width or y+h>picture.height:raise RuntimeError("Main-row public capture did not contain its complete wallet bounds")
    visible=" ".join(row[11] for row in rows)
    if not account_overview_visible(rows):
        raise RuntimeError("Main-row address copy left the account overview")
    matches=[row for row in rows if row[11]=="Ethereum" and y+145<int(row[7])<y+h-55]
    if len(matches)!=1:raise RuntimeError("Main-account Ethereum row was not uniquely visible")
    row=matches[0]
    row_y=int(row[7])+int(row[9])//2
    expected=palette()
    region=(x+w//2,row_y-35,x+w-12,row_y+36)
    states={name:public_icon_rectangles(picture,region,disabled=name=="disabled") for name in ("enabled","disabled")}
    centers={name:{((r[0]+r[2])//2,(r[1]+r[3])//2) for r in rectangles if abs((r[1]+r[3])//2-row_y)<=8} for name,rectangles in states.items()}
    observed=report.setdefault("mainRowCopy",{})
    observed.update(window=[x,y,w,h],ethereumRow=[int(row[6]),int(row[7]),int(row[8]),int(row[9])])
    fill_runs=[];clipped=False
    if len(centers["enabled"]|centers["disabled"])<2:
        # An incomplete rightmost control can only request a horizontal
        # reveal. It can never supply a click point before a new capture.
        for name,color in (("enabled",expected["button"]),("disabled",expected["disabled"])):
            for yy in range(row_y+9,row_y+14):
                runs=[]
                for xx in range(region[0],region[2]):
                    if max(abs(a-b) for a,b in zip(picture.getpixel((xx,yy)),color))<=3:
                        if not runs or xx!=runs[-1][-1]+1:runs.append([])
                        runs[-1].append(xx)
                for run in runs:
                    if 8<=len(run)<=63 and run[-1]>=region[2]-3:
                        fill_runs.append([name,run[0],yy,len(run)]);clipped=True
    all_rectangles={((rect[0]+rect[2])//2,(rect[1]+rect[3])//2):rect for rectangles in states.values() for rect in rectangles
                    if abs((rect[1]+rect[3])//2-row_y)<=8}
    if clipped or len(all_rectangles)==1:
        observed["controlState"]="clipped"
        return None
    if len(all_rectangles)!=2:
        path=REPORTS/(args.report_name+"-main-row-public-controls.png")
        picture.crop(region).save(path)
        report["mainRowCopyGeometryFailure"]={"window":list(geometry),"ethereumRow":[int(row[6]),int(row[7]),int(row[8]),int(row[9])],"fillRuns":fill_runs,"centers":{state:[list(point) for point in points] for state,points in centers.items()},"publicRegion":list(region),"artifact":path.name,"artifactSHA256":hashlib.sha256(path.read_bytes()).hexdigest()}
        raise RuntimeError("Ethereum row Copy/QR icons were not uniquely identified by their rendered rectangles")
    pair=address_action_pair(list(all_rectangles.values()))
    if action not in ("copy","qr"):raise RuntimeError("Unknown main-row address action")
    rect=pair[0 if action=="copy" else 1]
    point=((rect[0]+rect[2])//2,(rect[1]+rect[3])//2)
    if point not in centers["enabled"] or point in centers["disabled"]:
        observed["controlState"]="disabled"
        return None
    observed.update(controlState="enabled",buttonCenter=[(pair[0][0]+pair[0][2])//2,(pair[0][1]+pair[0][3])//2],renderedRectangles=[list(rect) for rect in pair],
                    copyButtonCenter=[(pair[0][0]+pair[0][2])//2,(pair[0][1]+pair[0][3])//2],
                    qrButtonCenter=[(pair[1][0]+pair[1][2])//2,(pair[1][1]+pair[1][3])//2])
    return point

def reveal_main_row_copy(geometry):
    # A normal horizontal wheel gesture reveals the table's clipped rightmost
    # column. The next capture must independently re-find the same Ethereum
    # row and whole button; no coordinates survive this scroll operation.
    if desktop.secret_window():raise PrivateWindowVisible("Refusing table scrolling while a private prompt is visible")
    window,_=desktop.wait("CryptoWallet")
    if desktop.geometry(window)!=geometry:raise RuntimeError("Main-row wallet geometry changed before horizontal reveal")
    x,y,w,h=geometry
    row=report["mainRowCopy"]["ethereumRow"]
    mod.T.XTestFakeMotionEvent(desktop.d,-1,x+w-50,row[1]+row[3]//2,0)
    mod.T.XTestFakeButtonEvent(desktop.d,7,1,0);mod.T.XTestFakeButtonEvent(desktop.d,7,0,0)
    mod.X.XFlush(desktop.d)
    time.sleep(.25)
    desktop.park_pointer()

def request_main_row_copy(seconds=30):
    sentinel=reset_public_clipboard()
    deadline=time.monotonic()+seconds
    requested=False
    timing=None
    next_click=0
    desktop.park_pointer()
    while time.monotonic()<deadline:
        if receive_dialog_state(desktop.windows())!="absent":
            raise RuntimeError("Unexpected native dialog during direct main-row address copy")
        if requested:
            value=public_copy_feedback(sentinel,timing)
            if value:
                rows,picture,geometry=public_rows(with_picture=True,with_geometry=True)
                if main_row_copy_target(rows,picture,geometry) is None:
                    raise RuntimeError("Main-row copy icon became unavailable after direct address copy")
                report.setdefault("addressCopyTiming",[]).append({key:value for key,value in timing.items() if key!="clickedAt"})
                return value
        if time.monotonic()>=next_click:
            rows,picture,geometry=public_rows(with_picture=True,with_geometry=True)
            point=main_row_copy_target(rows,picture,geometry)
            if point is None:
                if report["mainRowCopy"]["controlState"]=="clipped":
                    reveals=report["mainRowCopy"].get("horizontalReveals",0)
                    if reveals>=3:raise RuntimeError("Ethereum copy icon remained clipped after bounded horizontal reveal")
                    reveal_main_row_copy(geometry)
                    report["mainRowCopy"]["horizontalReveals"]=reveals+1
            elif desktop.secret_window():
                raise PrivateWindowVisible("Private prompt appeared before main-row address input")
            else:
                if desktop.geometry(desktop.wait("CryptoWallet")[0])!=geometry:
                    raise RuntimeError("Main-row wallet geometry changed before address input")
                desktop.focus(desktop.wait("CryptoWallet")[0])
                timing={"context":"main-account-row-icon","clickedAt":time.monotonic(),"measurement":"native clipboard observation upper bound before status OCR; input settling and window guard included"}
                desktop.click(*point)
                requested=True
                report.setdefault("mainRowCopy",{}).setdefault("attempts",0)
                report["mainRowCopy"]["attempts"]+=1
                desktop.park_pointer()
                next_click=time.monotonic()+.75
        time.sleep(.05)
    raise RuntimeError("Main-row address copy did not acknowledge a fresh clipboard write within its bounded deadline")

def main_row_copy(expected_address=None):
    stage("Main-account Ethereum row icon and direct validated address copy")
    copied=request_main_row_copy()
    stage("Main row copy preserves the main account")
    wait(account_overview_visible)
    if not account_overview_visible():raise RuntimeError("Main-row copy opened a wallet page")
    if not re.fullmatch(r"0x[0-9a-fA-F]{40}",copied):
        raise RuntimeError("Main-row copy did not return a complete Ethereum address")
    if expected_address is not None and copied!=expected_address:
        raise RuntimeError("Main-row copy differed from the independently derived Ethereum fixture address")
    report["mainRowCopy"]["clipboardSHA256"]=hashlib.sha256(copied.encode()).hexdigest()
    passed("Main-account row copy icon directly copies its validated address without opening a wallet tab or private dialog")
    return copied

def address_phrase_bounds(words,rows):
    # Locate static public labels geometrically. PSM 11 may assign adjacent
    # words different block IDs; labels still need one baseline and sane gaps.
    wanted=words.lower().split()
    normalized=lambda value:value.lower().strip("·.,:;()[]")
    result=[]
    for row in rows:
        if len(row)!=12:continue
        left,top,width,height=(int(row[index]) for index in (6,7,8,9))
        if width<=0 or not 8<=height<=36:continue
        if normalized(row[11])==" ".join(wanted):
            result.append((left,top,left+width,top+height))
        elif len(wanted)==2 and normalized(row[11])==wanted[0]:
            for other in rows:
                if len(other)!=12 or normalized(other[11])!=wanted[1]:continue
                x,y,w,h=(int(other[index]) for index in (6,7,8,9))
                if w>0 and 8<=h<=36 and 0<=x-(left+width)<=max(40,height*3) and abs(y+h//2-(top+height//2))<=6:
                    result.append((left,min(top,y),x+w,max(top+height,y+h)))
    return result

def receive_address_label(rows,geometry):
    x,y,w,h=geometry
    matches=[]
    for box in address_phrase_bounds("Receive address",rows):
        if not (x<box[0]<box[2]<x+w and y<box[1]<box[3]<y+h):continue
        cy=(box[1]+box[3])//2
        line=[row[11].lower().strip(".,:") for row in rows
              if abs(int(row[7])+int(row[9])//2-cy)<=6]
        if line==["receive","address"]:matches.append(box)
    if len(matches)!=1:raise RuntimeError("Standalone receive address body label was not uniquely visible")
    return matches[0]

def address_selection_target(context,rows,geometry,diagnostics=None):
    # OCR locates a visible public code token; only an independent exact OS
    # clipboard comparison determines whether the selected address is right.
    # No glyph is rewritten to the expected address and no DOM is inspected.
    if context not in ("overview","wallet","receive"):
        raise RuntimeError("Unknown public address-selection context")
    x,y,w,h=geometry
    if x<0 or y<0 or x+w>1600 or y+h>1100:
        raise RuntimeError("Public address-selection bounds exceed the owned display")
    if diagnostics is not None:diagnostics.update(view=context,window=list(geometry))
    inside=lambda box:x<box[0]<box[2]<x+w and y<box[1]<box[3]<y+h
    left_bound,right_bound=x+12,x+w-12
    visible=" ".join(row[11] for row in rows)
    if context=="overview":
        if not account_overview_visible(rows):
            raise RuntimeError("Address selection left the account overview")
        labels=[row for row in rows if row[11]=="Ethereum" and y+145<int(row[7])<y+h-55]
        if len(labels)!=1:raise RuntimeError("Ethereum selection row was not uniquely visible")
        center_y=int(labels[0][7])+int(labels[0][9])//2
        # An OCR fragment in Native balance or another wallet row is never an
        # address target. Require the ordered, same-baseline table headings.
        headers=[boxes for boxes in account_overview_headers(rows)
                 if all(inside(box) for box in boxes) and max(box[3] for box in boxes)<int(labels[0][7])-12
                 and boxes[0][0]-8<=int(labels[0][6])<boxes[1][0]-8]
        if len(headers)!=1:raise RuntimeError("Receive-address selection column was not uniquely visible")
        left_bound=headers[0][3][0]-8
        # The icon column is content-sized, not fixed to the window edge.
        # Its independently measured full rectangle bounds this address cell
        # and the single-line retry; including even part of the icon can make
        # Tesseract report a second, unrelated token beside the address.
        icon=(diagnostics or {}).get("copyIcon")
        if (not icon or len(icon)!=4 or not inside(icon)
            or abs((icon[1]+icon[3])//2-center_y)>8):
            raise RuntimeError("Public address Copy icon was not uniquely visible")
        right_bound=icon[0]-8
    elif context=="wallet":
        if not wallet_page_visible(rows):raise RuntimeError("Address selection left the wallet page")
        labels=address_phrase_bounds("Receive address",rows)
        icon=(diagnostics or {}).get("copyIcon")
        if not icon or len(icon)!=4 or not inside(icon):raise RuntimeError("Public address Copy icon was not uniquely visible")
        labels=[box for box in labels if inside(box) and icon and len(icon)==4 and abs((icon[1]+icon[3])//2-(box[1]+box[3])//2)<=24]
        if len(labels)!=1:raise RuntimeError("Public address label was not uniquely visible")
        label=labels[0];center_y=(label[1]+label[3])//2
        if not icon or not inside(icon):raise RuntimeError("Public address Copy icon was not uniquely visible")
        left_bound=label[2]+4;right_bound=icon[0]-8
    else:
        label=receive_address_label(rows,geometry)
        # The first address-code baseline below the standalone body label is
        # distinct from the title and the later network/account summary.
        code=[row for row in rows if int(row[7])>=label[3] and 0<=int(row[7])-label[3]<=60
              and (int(row[8])>=80 or re.match(r"[0Oo][xX]",row[11]))]
        if not code:raise RuntimeError("Public receive address code was not uniquely visible")
        center_y=min(int(row[7])+int(row[9])//2 for row in code)
    if right_bound-left_bound<80:raise RuntimeError("Public address selection column was clipped")
    if diagnostics is not None:diagnostics.update(column=[left_bound,right_bound],rowCenter=center_y)
    eligible=[]
    candidates=[]
    for row in rows:
        left,top,width,height=(int(row[index]) for index in (6,7,8,9))
        # PSM 6 can split a long rendered address into adjacent OCR tokens.
        # A unique visible prefix locates the native double-click only; the
        # fresh OS clipboard must still equal the complete independent address.
        if not 8<=height<=36 or abs(top+height//2-center_y)>20:continue
        address_like=re.fullmatch(r"[0Oo][xX][0-9A-Za-z]*|[0-9A-Fa-fOoIl]{8,64}",row[11].strip(".,:;()[]{}<>\"'`|"))
        if (address_like or width>=80) and left<right_bound and left+width>left_bound and not (inside((left,top,left+width,top+height)) and left_bound<=left and left+width<=right_bound):
            raise RuntimeError("Public address selection token was clipped by its column")
        if not (inside((left,top,left+width,top+height)) and left_bound<=left and left+width<=right_bound):continue
        eligible.append((left,top,width,height,row[11]))
        if width>=40 and re.fullmatch(r"[0Oo][xX][0-9A-Za-z]{4,64}",row[11]):
            candidates.append((left+width//2,top+height//2))
    if diagnostics is not None:diagnostics.update(prefixCandidates=len(candidates),eligibleBoxes=[list(box[:4]) for box in eligible])
    # PSM 11 can report a second short suffix box over the same rendered
    # glyphs. Retire only an exact, byte-preserving hex suffix beside one
    # complete hex prefix, ending at that prefix's measured right edge. No
    # expected SDK address is consulted; all other overlap remains fatal.
    prefixes=[box for box in eligible if re.fullmatch(r"0x[0-9A-Fa-f]{40}",box[4])]
    deduplicated=[]
    if len(prefixes)==1 and len(candidates)==1:
        prefix=prefixes[0];right=prefix[0]+prefix[2];baseline=prefix[1]+prefix[3]/2
        for box in eligible:
            if box==prefix:continue
            suffix=box[4]
            if (re.fullmatch(r"[0-9A-Fa-f]{1,8}",suffix) and prefix[4].endswith(suffix)
                and prefix[0]<=box[0]<right and box[2]<prefix[2]/2
                and abs(box[0]+box[2]-right)<=2 and abs(box[1]+box[3]/2-baseline)<=3):
                deduplicated.append(box)
        if deduplicated:eligible=[box for box in eligible if box not in deduplicated]
    if diagnostics is not None:diagnostics["containedExactSuffixBoxesRetired"]=len(deduplicated)
    ordered=sorted(eligible)
    if any(b[0]<a[0]+a[2] and abs(b[1]+b[3]//2-(a[1]+a[3]//2))<=6 for a,b in zip(ordered,ordered[1:])):
        raise RuntimeError("Overlapping public address OCR chunks were ambiguous")
    # Keep the existing unique prefix locator first. It supplies a click point,
    # never expected clipboard text or proof of the address's actual contents.
    if len(candidates)==1:return candidates[0]
    if candidates:raise RuntimeError("Public address selection token was not uniquely visible")
    chunks=[]
    for left,top,width,height,value in sorted(eligible):
        value=value.strip(".,:;()[]{}<>\"'`|")
        if value and re.fullmatch(r"[0-9A-Za-z]+",value):chunks.append((left,top,width,height,value))
    runs=[]
    for chunk in chunks:
        if runs:
            previous=runs[-1][-1]
            gap=chunk[0]-(previous[0]+previous[2])
            if gap<0:raise RuntimeError("Overlapping public address OCR chunks were ambiguous")
            if gap<=max(32,chunk[3]*2) and abs(chunk[1]+chunk[3]//2-(previous[1]+previous[3]//2))<=6:
                runs[-1].append(chunk);continue
        runs.append([chunk])
    fallback=[]
    for run in runs:
        value="".join(chunk[4] for chunk in run)
        width=run[-1][0]+run[-1][2]-run[0][0]
        # No OCR glyph is repaired or compared to an expected address. A
        # split 0 / x / body, punctuation-wrapped prefix or body-only fragment
        # may locate text in the independently anchored address cell.
        if width<40 or not 6<=len(value)<=66:continue
        prefixed=re.fullmatch(r"[0Oo][xX][0-9A-Za-z]{4,64}",value)
        body=re.fullmatch(r"[0-9A-Fa-fOoIl]{8,64}",value)
        if not prefixed and not body:continue
        target=max(run,key=lambda chunk:chunk[2])
        fallback.append((target[0]+target[2]//2,target[1]+target[3]//2))
    if diagnostics is not None:diagnostics.update(chunkRuns=[[[v[0],v[1],v[2],v[3]] for v in run] for run in runs],fallbackCandidates=len(fallback))
    if len(fallback)==1:return fallback[0]
    if fallback:raise RuntimeError("Public address selection token was not uniquely visible")
    # OCR may put punctuation or non-Latin lookalikes inside the one rendered
    # address word. Its spelling is not evidence. Within the uniquely anchored
    # public address cell, locate a single wide geometric text run instead;
    # fresh exact native clipboard equality remains the only content proof.
    geometric_runs=[]
    for chunk in sorted(eligible):
        if geometric_runs:
            previous=geometric_runs[-1][-1]
            gap=chunk[0]-(previous[0]+previous[2])
            if gap<=max(32,chunk[3]*2) and abs(chunk[1]+chunk[3]//2-(previous[1]+previous[3]//2))<=6:
                geometric_runs[-1].append(chunk);continue
        geometric_runs.append([chunk])
    geometric=[]
    for run in geometric_runs:
        if run[-1][0]+run[-1][2]-run[0][0]<80:continue
        target=max(run,key=lambda chunk:chunk[2])
        geometric.append((target[0]+target[2]//2,target[1]+target[3]//2))
    if diagnostics is not None:diagnostics.update(geometricRuns=[[[v[0],v[1],v[2],v[3]] for v in run] for run in geometric_runs],geometricCandidates=len(geometric))
    if len(geometric)!=1:raise RuntimeError("Public address selection token was not uniquely visible")
    return geometric[0]

def native_copy_shortcut(shortcut):
    keys={"Ctrl+C":("Control_L","c"),"Ctrl+Shift+C":("Control_L","Shift_L","c"),"Ctrl+Insert":("Control_L","Insert")}
    if shortcut not in keys:raise RuntimeError("Unsupported public copy shortcut")
    codes=[mod.X.XKeysymToKeycode(desktop.d,mod.X.XStringToKeysym(name.encode("ascii"))) for name in keys[shortcut]]
    if not all(codes):raise RuntimeError("Owned X11 keyboard map lacks a required copy key")
    pressed=[]
    try:
        for code in codes:
            mod.T.XTestFakeKeyEvent(desktop.d,code,1,0)
            pressed.append(code)
    finally:
        for code in reversed(pressed):mod.T.XTestFakeKeyEvent(desktop.d,code,0,0)
        mod.X.XFlush(desktop.d)
    time.sleep(.15)

def x11_selection_state():
    # Only fixed numeric metadata from this owned X11 server. No text,
    # process argument, environment or private screen is retained here.
    mod.X.XGetInputFocus.argtypes=[C.c_void_p,C.POINTER(C.c_ulong),C.POINTER(C.c_int)]
    mod.X.XGetSelectionOwner.argtypes=[C.c_void_p,C.c_ulong]
    mod.X.XGetSelectionOwner.restype=C.c_ulong
    focus,revert=C.c_ulong(),C.c_int()
    mod.X.XGetInputFocus(desktop.d,C.byref(focus),C.byref(revert))
    owners={name:int(mod.X.XGetSelectionOwner(desktop.d,mod.X.XInternAtom(desktop.d,name.encode("ascii"),0)))
            for name in ("CLIPBOARD","PRIMARY")}
    return {"focusWindow":focus.value,"selectionOwners":owners}

def address_selection_single_line(context,rows,geometry,diagnostics,picture):
    # PSM6/11 occasionally emit overlapping boxes over one rendered address.
    # Decode only this already guard-checked, immutable public capture again
    # as a single line. No expected clipboard value, glyph repair, fresh
    # screen capture or ignored locator assertion enters this retry.
    retry={"psm":7,"capturedPixelsOnly":True,"decodedBoxes":[]}
    diagnostics["singleLineRetry"]=retry
    def fail(code,message):
        retry["failureCode"]=code
        raise RuntimeError(message)
    receive_window=diagnostics.get("receiveCaptureWindow")
    if context not in ("overview","wallet") and not (context=="receive" and type(receive_window) is int and receive_window>0):
        fail("private_context","Single-line address retry requires a public context")
    if diagnostics.get("window")!=list(geometry):
        fail("window_changed","Single-line address retry window changed")
    if context!="receive" and desktop.secret_window():
        fail("private_window","Single-line address retry requires an unchanged public window")
    x,y,w,h=geometry
    column=diagnostics.get("column",[]);center=diagnostics.get("rowCenter")
    if (len(column)!=2 or not all(type(v) is int for v in (*column,center)) or picture is None or picture.mode!="RGB"
        or not x<column[0]<column[1]<x+w or column[1]-column[0]<80
        or not y<center-20<center+20<y+h or not 0<=x<x+w<=picture.width or not 0<=y<y+h<=picture.height):
        fail("invalid_column","Single-line address retry bounds were invalid")
    if context=="receive":
        # Receive is a public address inside the otherwise private modal path.
        # Classify the immutable source frame and the current exact dialog;
        # passwords, phrases, stale/foreign windows and arbitrary modal text
        # never become eligible for the public-address retry or diagnostics.
        desktop.assert_dialog_owner(receive_window)
        observed=desktop.dialog_capture()
        if (not observed or observed[0]!=receive_window or observed[2]!=geometry
            or not dialog_heading_matches(picture,geometry,"Verify receive address")
            or not dialog_heading_matches(observed[1],observed[2],"Verify receive address")):
            fail("receive_changed","Single-line address retry requires the unchanged verified Receive dialog")
        receive_address_label(rows,geometry)
    boxes=diagnostics.get("eligibleBoxes",[])
    retry["column"]=list(column)
    retry["eligibleBoxCount"]=len(boxes)
    if not boxes:
        fail("missing_glyphs","Single-line address retry has no verified glyph bounds")
    top,bottom=center-20,center+20
    for box in boxes:
        if (not isinstance(box,(list,tuple)) or len(box)!=4 or not all(type(v) is int for v in box)
            or not 8<=box[3]<=36 or not column[0]<=box[0]<box[0]+box[2]<=column[1] or not top<=box[1]<box[1]+box[3]<=bottom):
            fail("invalid_glyph_bounds","Single-line address retry glyph bounds exceeded its column")
    ordered_boxes=sorted(boxes)
    edge=ordered_boxes[0][0]+ordered_boxes[0][2]
    baseline=ordered_boxes[0][1]+ordered_boxes[0][3]//2
    for xx,yy,ww,hh in ordered_boxes[1:]:
        if xx-edge>max(32,hh*2) or abs(yy+hh//2-baseline)>6:
            fail("separate_glyph_runs","Single-line address retry did not locate a unique address run")
        edge=max(edge,xx+ww)
    glyph_left=min(box[0] for box in boxes);glyph_right=max(box[0]+box[2] for box in boxes)
    left,right=max(column[0],glyph_left-8),min(column[1],glyph_right+8)
    retry["glyphEnvelope"]=[glyph_left,min(box[1] for box in boxes),glyph_right,max(box[1]+box[3] for box in boxes)]
    retry["crop"]=[left,top,right,bottom]
    crop=picture.crop((left,top,right,bottom))
    deadline=time.monotonic()+20
    retry["attempts"]=[]
    class DecodeFailure(RuntimeError):pass
    def decode_line(mode,scale):
        attempt={"psm":mode,"scale":scale,"decodedBoxes":[]}
        retry["attempts"].append(attempt)
        def invalid(code,message):
            attempt["failureCode"]=code
            raise DecodeFailure(code,message)
        data=io.BytesIO()
        crop.resize((crop.width*scale,crop.height*scale),Image.Resampling.LANCZOS).save(data,format="PNG")
        remaining=deadline-time.monotonic()
        if remaining<=0:invalid("decoder_deadline","Single-line address retry exceeded its decoder deadline")
        try:raw=subprocess.check_output(["tesseract","stdin","stdout","--psm",str(mode),"tsv"],input=data.getvalue(),stderr=subprocess.DEVNULL,timeout=remaining)
        except Exception:
            retry.update(attempt);retry["failureCode"]="decoder_failed"
            raise
        decoded=[]
        for line in raw.decode().splitlines()[1:]:
            fields=line.split("\t")
            if len(fields)!=12 or not fields[11].strip():continue
            try:rx,ry,rw,rh=(int(fields[i]) for i in (6,7,8,9))
            except ValueError:invalid("decoded_geometry","Single-line address retry token geometry was invalid")
            # A raw escaping endpoint cannot disappear through downscaling.
            if min(rx,ry)<0 or rw<=0 or rh<=0 or rx+rw>crop.width*scale or ry+rh>crop.height*scale:
                invalid("decoded_bounds","Single-line address retry token exceeded its bounds")
            xx,yy=rx//scale,ry//scale
            ww=(rx+rw+scale-1)//scale-xx;hh=(ry+rh+scale-1)//scale-yy
            attempt["decodedBoxes"].append({"box":[left+xx,top+yy,ww,hh],"length":len(fields[11])})
            if not 0<=xx<xx+ww<=right-left or not 0<=yy<yy+hh<=40:
                invalid("decoded_bounds","Single-line address retry token exceeded its bounds")
            if not 8<=hh<=36:
                invalid("decoded_glyph_height","Single-line address retry token exceeded its bounds")
            fields[6:10]=[str(left+xx),str(top+yy),str(ww),str(hh)]
            decoded.append(fields)
        # Spelling supplies coordinates only. Each complete decode must be
        # one bounded, adjacent, nonoverlapping hex-like run without repair.
        ordered=sorted(decoded,key=lambda row:int(row[6]))
        if not ordered:invalid("no_decoded_tokens","Single-line address retry did not locate a unique address run")
        for before,after in zip(ordered,ordered[1:]):
            bx,by,bw,bh=(int(before[i]) for i in (6,7,8,9))
            ax,ay,aw,ah=(int(after[i]) for i in (6,7,8,9))
            if not 0<=ax-(bx+bw)<=max(32,ah*2) or abs(ay+ah//2-(by+bh//2))>6:
                invalid("decoded_separate_runs","Single-line address retry did not locate a unique address run")
        value="".join(row[11].strip(".,:;()[]{}<>\"'`|") for row in ordered)
        if (not 6<=len(value)<=66
            or not re.fullmatch(r"[0Oo][xX][0-9A-Fa-fOoIl]{4,64}|[0-9A-Fa-fOoIl]{8,64}",value)):
            attempt["runLength"]=len(value)
            invalid("decoded_lexical_run","Single-line address retry did not locate a unique address run")
        retry.update(attempt)
        return ordered
    modes=((7,3),(13,1),(7,4)) if context=="receive" else ((7,3),)
    for index,(mode,scale) in enumerate(modes):
        try:
            ordered=decode_line(mode,scale)
            break
        except DecodeFailure as error:
            # PSM7 can repeat nested word boxes even over a single rendered
            # address. A raw-line decode reuses exactly the same crop once;
            # it cannot combine/drop chunks or change any validity check.
            if index==0 and len(modes)>1 and error.args[0]=="decoded_separate_runs":continue
            # Native-size PSM13 can turn a contained suffix into a token as
            # tall as this whole crop. Reject that token, then try one fixed
            # higher-resolution line decode of the identical pixels. Raw or
            # projected crop escapes never qualify for this final attempt.
            if context=="receive" and index==1 and error.args[0]=="decoded_glyph_height":continue
            retry.update(retry["attempts"][-1])
            fail(*error.args)
    retained=[]
    for row in rows:
        xx,yy,ww,hh=(int(row[i]) for i in (6,7,8,9))
        if left<xx+ww and xx<right and top<=yy+hh//2<=bottom:continue
        retained.append(row)
    retry["adjacentTokenCount"]=len(ordered)
    return retained+ordered

def retain_address_retry_failure(context,window,geometry,picture,retry):
    retry["publicFailureCapture"]={"retained":False,"reason":"validated_public_crop_unavailable"}
    bounds=retry.get("crop",[])
    x,y,w,h=geometry
    if (context not in ("overview","wallet") or retry.get("capturedPixelsOnly") is not True
        or len(bounds)!=4 or not all(type(v) is int for v in bounds) or picture is None or picture.mode!="RGB"
        or not 0<=x<x+w<=picture.width or not 0<=y<y+h<=picture.height
        or not x<bounds[0]<bounds[2]<x+w or not y<bounds[1]<bounds[3]<y+h):return
    path=REPORTS/(args.report_name+"-public-address-line-failure.png")
    temporary=path.with_suffix(".png.tmp")
    published=False
    def verify():
        if desktop.secret_window() or desktop.geometry(window)!=geometry:raise RuntimeError("capture no longer public")
        desktop.assert_dialog_owner(window)
    try:
        verify()
        picture.crop(tuple(bounds)).save(temporary,format="PNG")
        verify()
        temporary.replace(path);published=True
        retry["publicFailureCapture"]={"artifact":path.name,"sha256":hashlib.sha256(path.read_bytes()).hexdigest(),"immutableFrame":True}
    except Exception:
        if published:path.unlink(missing_ok=True)
        retry["publicFailureCapture"]={"retained":False,"reason":"owned_public_frame_unavailable"}
    finally:temporary.unlink(missing_ok=True)

def selected_address_copy(context,expected_address):
    stage("Locate actual "+context+" public address before selecting it")
    sentinel=reset_public_clipboard()
    if clipboard(sentinel,selection_name="PRIMARY")!=sentinel:
        raise RuntimeError("Owned PRIMARY selection did not acknowledge its fresh public sentinel")
    if context=="receive":
        if receive_dialog_state(desktop.windows())!="ready":
            raise RuntimeError("Public receive selection lost its exact verified window")
        window,_=desktop.wait("Verify receive address",30)
        private_primary("Verify receive address")
        rows,captured,geometry,window=private_rows("Verify receive address",with_picture=True)
        x,y,_,_=geometry
        rows=[list(row) for row in rows]
        for row in rows:
            row[6]=str(int(row[6])+x);row[7]=str(int(row[7])+y)
    else:
        rows,captured,geometry=public_rows(with_picture=True,with_geometry=True)
        window,_=desktop.wait("CryptoWallet")
    locator={"receiveCaptureWindow":window} if context=="receive" else {}
    if context=="overview":
        point=main_row_copy_target(rows,captured,geometry)
        if point is None:
            raise RuntimeError("Overview address selection requires its complete enabled Copy icon")
        rectangles=report.get("mainRowCopy",{}).get("renderedRectangles",[])
        matching=[rect for rect in rectangles if ((rect[0]+rect[2])//2,(rect[1]+rect[3])//2)==point]
        if len(matching)!=1:
            raise RuntimeError("Overview address Copy icon rectangle was ambiguous")
        locator["copyIcon"]=list(matching[0])
    elif context=="wallet":
        # Bind the header icons and code to the same guarded public frame.
        _,rect=address_icon_target(rows,captured,geometry)
        locator["copyIcon"]=list(rect)
    try:
        try:point=address_selection_target(context,rows,geometry,locator)
        except RuntimeError as error:
            if str(error)!="Overlapping public address OCR chunks were ambiguous":raise
            rows=address_selection_single_line(context,rows,geometry,locator,captured)
            point=address_selection_target(context,rows,geometry,locator)
    except Exception:
        retry=locator.get("singleLineRetry",{})
        if context in ("overview","wallet"):
            retain_address_retry_failure(context,window,geometry,captured,retry)
        raise
    finally:report.setdefault("addressSelectionLocator",[]).append(locator)
    report.setdefault("addressSelectionGeometry",[]).append({"view":context,"window":list(geometry),"point":list(point),
        "publicCodeBoxes":[[int(row[index]) for index in (6,7,8,9)] for row in rows if re.match(r"[0Oo][xX]",row[11])]})
    desktop.focus(window)
    current_geometry=lambda:desktop.prompt_geometry("Verify receive address") if context=="receive" else desktop.geometry(window)
    if current_geometry()!=geometry:raise RuntimeError("Address-selection window moved before input")
    if context!="receive" and desktop.secret_window():raise PrivateWindowVisible("Private prompt appeared before public address input")
    box=(point[0]-160,point[1]-18,point[0]+160,point[1]+18)
    before=desktop.image().crop(box)
    desktop.click(*point);desktop.click(*point)
    after=desktop.image().crop(box)
    primary=clipboard(selection_name="PRIMARY")
    selection_color=(65,102,87) if appearance["theme"]=="dark" else (204,227,215)
    report.setdefault("addressSelectionGeometry",[])[-1].update(primaryLength=len(primary),primaryMatchesExpected=primary==expected_address,
        changedPixels=sum(a!=b for a,b in zip(before.getdata(),after.getdata())),
        selectionColorPixels=sum(pixel==selection_color for pixel in after.getdata()),nativeState=x11_selection_state())
    del before,after,primary
    # Native copying does not navigate or change this public view. Measure
    # before selecting once, then exercise the same real selection with all
    # three shortcuts. Highlighted text need not remain readable to OCR.
    for index,shortcut in enumerate(("Ctrl+C","Ctrl+Shift+C","Ctrl+Insert")):
        stage("Actual "+context+" selected-address "+shortcut)
        if index:sentinel=reset_public_clipboard()
        if current_geometry()!=geometry:raise RuntimeError("Address-selection window moved between shortcuts")
        if context=="receive":
            if receive_dialog_state(desktop.windows())!="ready":
                raise RuntimeError("Selected receive address lost its exact verified window")
        elif desktop.secret_window():
            raise PrivateWindowVisible("Private prompt appeared during public address selection")
        if context=="overview":
            visible=text()
            if not account_overview_visible() or wallet_page_visible():
                raise RuntimeError("Selecting an overview address navigated to a wallet")
        if clipboard()!=sentinel:
            raise RuntimeError("Selecting an address changed CLIPBOARD without a copy shortcut")
        native_copy_shortcut(shortcut)
        observed={"value":sentinel}
        def exact_clipboard():
            observed["value"]=clipboard()
            return observed["value"]==expected_address
        try:wait(exact_clipboard,10)
        except RuntimeError:
            value=observed["value"]
            report.setdefault("keyboardCopyFailure",[]).append({"view":context,"shortcut":shortcut,
                "sentinelUnchanged":value==sentinel,"observedLength":len(value),"observedSHA256":hashlib.sha256(value.encode()).hexdigest(),
                "nativeState":x11_selection_state(),"primaryMatchesExpected":clipboard(selection_name="PRIMARY")==expected_address})
            raise RuntimeError("Selected public address did not reach the independent OS clipboard: "+context+" "+shortcut)
        report.setdefault("keyboardCopies",[]).append({"view":context,"shortcut":shortcut,"matchesIndependentAddress":True,"freshSentinelReplaced":True})
    passed("Actual "+context+" selected public address copies exactly with Ctrl+C, Ctrl+Shift+C and Ctrl+Insert")

def clipboard_campaign(expected_address,secret):
    selected_address_copy("overview",expected_address)
    click("Ethereum")
    wait(lambda:wallet_page_visible())
    stage("Copy actual Ethereum wallet-header address from its measured Copy/QR pair")
    if request_receive_copy()!=expected_address:
        raise RuntimeError("Wallet copy button changed its independently known address")
    selected_address_copy("wallet",expected_address)
    receive_qr_campaign(expected_address,select_address=True)
    # Standard clipboard paste works in the same main-window password dialog.
    # This is the fixed public disposable fixture, never a user credential.
    click("Settings",top=True);click_settings_subtab("Wallet")
    click("Back up recovery phrase")
    desktop.wait("Back up recovery phrase",30)
    desktop.accept("Back up recovery phrase")
    desktop.wait("Confirm app password",30)
    desktop.inputs("Confirm app password",[""])
    if clipboard(secret)!=secret:raise RuntimeError("Disposable clipboard password fixture was not acknowledged")
    desktop.key("v",ctrl=True)
    serve_owned_clipboard()
    desktop.key("Return")
    desktop.wait("Back up recovery phrase",30)
    if recorded is None or numbered_phrase("Back up recovery phrase",len(recorded.split()),expected=recorded)!=recorded:
        raise RuntimeError("Password paste failed to authenticate the unchanged recovery phrase")
    desktop.accept("Back up recovery phrase")
    wait(lambda:not desktop.secret_window())
    click("Account 0",top=True)
    passed("Ordinary Ctrl+V password entry authenticates the exact recovery phrase in a dialog inside the main application window")

def receive_dialog_rows(picture,geometry):
    # A single immutable, ownership-checked Receive frame supplies both OCR
    # passes. Footer sparsity beside a QR image is a separate decoding task;
    # it never permits spelling repair or a missing/duplicate Close label.
    x,y,w,h=geometry
    if picture.mode!="RGB" or x<0 or y<0 or x+w>picture.width or y+h>picture.height or h<150:
        raise RuntimeError("Receive OCR exceeds its owned dialog capture")
    def decode(bounds,scale,mode):
        left,top,right,bottom=bounds
        image=picture.crop(bounds).convert("L")
        if appearance["theme"]=="dark":image=ImageOps.invert(image)
        data=io.BytesIO();image.resize(((right-left)*scale,(bottom-top)*scale),Image.Resampling.LANCZOS).save(data,format="PNG")
        raw=subprocess.check_output(["tesseract","stdin","stdout","--psm",str(mode),"tsv"],input=data.getvalue(),stderr=subprocess.DEVNULL,timeout=20)
        result=[]
        for line in raw.decode().splitlines()[1:]:
            row=line.split("\t")
            if len(row)!=12 or not row[11].strip():continue
            raw_x,raw_y,raw_w,raw_h=(int(row[index]) for index in (6,7,8,9))
            if min(raw_x,raw_y)<0 or raw_w<=0 or raw_h<=0 or raw_x+raw_w>(right-left)*scale or raw_y+raw_h>(bottom-top)*scale:
                report.setdefault("receiveInvalidOCRGeometry",[]).append({"mode":mode,"scale":scale,
                    "rawBox":[raw_x,raw_y,raw_w,raw_h],"scaledCrop":[(right-left)*scale,(bottom-top)*scale],"rawOCRRetained":False})
                raise RuntimeError("Receive OCR token exceeds its immutable crop")
            # Validate in OCR pixels before projecting the two endpoints.
            # A contained subpixel glyph still occupies a source pixel; an
            # escaping raw endpoint must never disappear through rounding.
            xx,yy=raw_x//scale,raw_y//scale
            ww=(raw_x+raw_w+scale-1)//scale-xx
            hh=(raw_y+raw_h+scale-1)//scale-yy
            row[6:10]=[str(left+xx),str(top+yy),str(ww),str(hh)]
            result.append(row)
        return result
    footer_top=y+h-100
    rows=decode((x,y,x+w,y+h),3,6)
    full_footer=[row for row in rows if int(row[7])+int(row[9])>footer_top]
    full_close=address_phrase_bounds("Close",full_footer)
    forbidden=[row for row in full_footer if row[11].lower().strip(".,:") in ("copy","cancel","done")]
    report.setdefault("receiveFullFooterOCR",[]).append({"closeLabels":[list(box) for box in full_close],
        "removedActionCounts":{word:sum(row[11].lower().strip(".,:")==word for row in forbidden) for word in ("copy","cancel","done")},"rawOCRRetained":False})
    if len(full_close)>1:raise RuntimeError("Receive dialog full-frame OCR contains multiple Close footer actions")
    rows=[row for row in rows if int(row[7])+int(row[9])<=footer_top]
    footer=[]
    for mode in (11,7):
        observed=decode((x,footer_top,x+w,y+h),4,mode)
        close=address_phrase_bounds("Close",observed)
        report.setdefault("receiveFooterOCR",[]).append({"bounds":[x,footer_top,w,100],"mode":mode,"closeLabels":[list(box) for box in close],
            "removedActionCounts":{word:sum(row[11].lower().strip(".,:")==word for row in observed) for word in ("copy","cancel","done")},"recognizedWords":len(observed),"rawOCRRetained":False})
        footer.extend(observed)
        if close:break
    # A retry can add a missed exact label; it cannot erase negative evidence
    # from the full frame. Merge only overlapping readings of the same Close.
    for row in full_footer:
        if row[11].lower().strip(".,:")!="close":continue
        left,top,width,height=(int(row[index]) for index in (6,7,8,9))
        if not any(max(left,box[0])<min(left+width,box[2]) and max(top,box[1])<min(top+height,box[3])
                   and abs(left+width//2-(box[0]+box[2])//2)<=8 and abs(top+height//2-(box[1]+box[3])//2)<=8
                   for box in address_phrase_bounds("Close",footer)):
            footer.append(row)
    return rows+footer+forbidden

def receive_close_button(picture,geometry,label):
    # The filled Close button can produce small false icon rectangles between
    # its white letters. Measure its complete connected primary-color fill;
    # only fragments wholly inside this one proven button can be ignored.
    x,y,w,h=geometry
    left,top,right,bottom=label
    footer_top=y+h-100
    if not (x<left<right<x+w and footer_top<top<bottom<y+h):
        raise RuntimeError("Close label exceeds its owned footer")
    primary=palette()["primary"]
    filled=lambda xx,yy:max(abs(a-b) for a,b in zip(picture.getpixel((xx,yy)),primary))<=3
    seeds=[(xx,yy) for yy in range(top,bottom) for xx in range(left,right) if filled(xx,yy)]
    if not seeds:raise RuntimeError("Close label has no enabled primary button fill")
    pending=[seeds[0]];seen=set();pixels=[]
    while pending:
        point=pending.pop()
        if point in seen:continue
        seen.add(point)
        if len(seen)>65536:raise RuntimeError("Close fill exceeded its bounded button geometry")
        xx,yy=point
        if not (x<=xx<x+w and footer_top<=yy<y+h) or not filled(xx,yy):continue
        pixels.append(point)
        pending.extend(((xx-1,yy),(xx+1,yy),(xx,yy-1),(xx,yy+1)))
    rect=(min(xx for xx,_ in pixels),min(yy for _,yy in pixels),max(xx for xx,_ in pixels)+1,max(yy for _,yy in pixels)+1)
    l,t,r,b=rect
    if not (x<l<left<right<r<x+w and footer_top<t<top<bottom<b<y+h
            and 26<=r-l<=256 and 26<=b-t<=80 and len(pixels)>=(r-l)*(b-t)//2):
        raise RuntimeError("Close fill did not form one complete enabled footer button")
    return rect

def receive_dialog_observation(rows,picture,geometry):
    x,y,w,h=geometry
    label=receive_address_label(rows,geometry)
    close=address_phrase_bounds("Close",rows)
    close=[box for box in close if x<box[0]<box[2]<x+w and y+h-100<box[1]<box[3]<y+h]
    if len(close)!=1:raise RuntimeError("Receive dialog did not show one complete Close footer action")
    if any(row[11].lower().strip(".,:")==word for row in rows for word in ("copy","cancel","done")):
        raise RuntimeError("Receive dialog retained a removed Copy, Cancel or Done action")
    close_button=receive_close_button(picture,geometry,close[0])
    controls=public_icon_rectangles(picture,(x+12,max(y,label[1]-8),x+w-12,y+h-12))
    unexpected=[rect for rect in controls if not (close_button[0]<=rect[0]<rect[2]<=close_button[2] and close_button[1]<=rect[1]<rect[3]<=close_button[3])]
    if unexpected:
        report["receiveIconGeometryFailure"]={"dialog":list(geometry),"bodyLabel":list(label),"closeLabel":list(close[0]),"detectedRectangles":[list(rect) for rect in controls],"unexpectedRectangles":[list(rect) for rect in unexpected]}
        raise RuntimeError("Receive dialog retained an internal icon button")
    return {"closeLabel":list(close[0]),"closeButton":list(close_button),"bodyAddressLabel":list(label),"internalCopyAbsent":True,"cancelAndDoneAbsent":True}

def receive_qr_campaign(expected_address=None,overview=False,select_address=False):
    # Actual pixels and fresh native clipboard reads only. Dialog pixels/OCR
    # stay in memory; retained diagnostics contain public geometry and hashes.
    for dismissal in ("Close","Escape"):
        stage("Open owned receive QR and dismiss with "+dismissal)
        sentinel=reset_public_clipboard()
        if overview:
            rows,picture,geometry=public_rows(with_picture=True,with_geometry=True)
            point=main_row_copy_target(rows,picture,geometry,action="qr")
            if point is None:raise RuntimeError("Overview QR requires its complete enabled address-action pair")
            window,_=desktop.wait("CryptoWallet")
            if desktop.secret_window() or desktop.geometry(window)!=geometry:raise RuntimeError("Overview changed before QR input")
            desktop.focus(window);desktop.click(*point);desktop.park_pointer()
        else:click("Receive QR")
        window,_=desktop.wait("Verify receive address",30)
        private_primary("Verify receive address")
        captured=desktop.dialog_capture()
        if not captured or captured[0]!=window or not dialog_heading_matches(captured[1],captured[2],"Verify receive address"):
            raise RuntimeError("Receive dialog changed before its owned immutable capture")
        desktop.assert_dialog_owner(window)
        _,picture,geometry=captured
        rows=receive_dialog_rows(picture,geometry)
        try:observation=receive_dialog_observation(rows,picture,geometry)
        except RuntimeError:
            # This exact Go-owned Receive prompt contains only the public
            # address/network/QR, never phrase/password/credential fields.
            # Other private dialogs remain excluded from retained images.
            if desktop.wait("Verify receive address",30)[0]==window and desktop.prompt_geometry("Verify receive address")==geometry:
                desktop.assert_dialog_owner(window)
                path=REPORTS/(args.report_name+"-receive-public-failure.png")
                x,y,w,h=geometry;picture.crop((x,y,x+w,y+h)).save(path)
                report["receivePublicFailureCapture"]={"artifact":path.name,"sha256":hashlib.sha256(path.read_bytes()).hexdigest(),"scope":"Exact owned Go Receive address/network/QR view only; no phrase/password/credential fields","immutableFrame":True}
            raise
        if clipboard()!=sentinel:raise RuntimeError("Opening receive QR unexpectedly changed the native clipboard")
        if select_address:
            if expected_address is None:raise RuntimeError("Receive address selection requires an independent fixture address")
            selected_address_copy("receive",expected_address)
        if desktop.wait("Verify receive address",30)[0]!=window or desktop.prompt_geometry("Verify receive address")!=geometry:
            raise RuntimeError("Receive dialog changed before dismissal")
        if dismissal=="Close":desktop.accept("Verify receive address")
        else:desktop.focus(window);desktop.key("Escape")
        wait(lambda:not desktop.secret_window(),15)
        visible=text()
        if any(word in visible for word in ("REQUEST_DENIED","REQUEST_CANCELLED","Operation failed")):
            raise RuntimeError("Ordinary receive dismissal surfaced an operation error")
        if overview and not account_overview_visible():raise RuntimeError("Receive QR dismissal changed its overview")
        if not overview and not wallet_page_visible():raise RuntimeError("Receive QR dismissal changed its wallet")
        if clipboard()!=(expected_address if select_address else sentinel):raise RuntimeError("Dismissing receive QR unexpectedly changed the native clipboard")
        observation.update(dismissal=dismissal,view="overview" if overview else "wallet",normalDismissal=True)
        report.setdefault("receiveQR",[]).append(observation)
    passed("QR icon opens the Go-owned receive dialog with one Close action; Close and Escape dismiss normally without changing the wallet")

def dismiss_receive_copy_hover(window):
    # The icon's ordinary native title tooltip is another transient X11
    # window. Move away, then observe its actual disappearance before the
    # unchanged strict single-window/process ownership check. Never ignore
    # an unrelated window or accept a different prompt as clipboard success.
    desktop.park_pointer()
    wait(lambda:len(windows:=desktop.windows())==1 and windows[0][0]==window,10)
    desktop.assert_dialog_owner(window)

# TON stays last: the following Receive/Send checks use its still-open wallet.
def addresses(networks=("Ethereum", "Base", "HyperEVM", "HyperCore", "NEAR", "Aptos", "Arbitrum", "Bitcoin", "TON")):
    result = {}
    # These are the display labels in the pinned mainnet registry.
    for network in networks:
        report["currentStep"] = "Select main account before " + network
        click("Account 0", top=True)
        scroll_public(4,35)
        # Some network labels contain an ecosystem prefix; match the unique word.
        report["currentStep"] = "Select " + network + " wallet row"
        deadline=time.monotonic()+30
        while time.monotonic()<deadline:
            if wallet_page_visible():break
            click(network)
            time.sleep(.15)
        report["currentStep"] = "Wait for " + network + " wallet page"
        wait(lambda: wallet_page_visible())
        report["currentStep"] = "Request " + network + " address copy"
        value=request_receive_copy()
        pattern = {"Bitcoin":r"bc1q[023456789acdefghjklmnpqrstuvwxyz]{38}","NEAR":r"[0-9a-f]{64}","Aptos":r"0x[0-9a-fA-F]{64}","TON":r"[UE]Q[A-Za-z0-9_-]{46}"}.get(network,r"0x[0-9a-fA-F]{40}")
        if not re.fullmatch(pattern,value):
            raise RuntimeError("Fresh copied address did not match the selected network: "+network)
        result[network] = value
        report.setdefault("walletsObserved",[]).append(network)
        save()
        if network == "Ethereum":
            ethereum_tokens(value)
        if network != "TON":
            report["currentStep"] = "Close " + network + " wallet tab by middle click"
            deadline=time.monotonic()+30
            while time.monotonic()<deadline:
                rows=public_rows();words=" ".join(r[11] for r in rows)
                _,main_y,_,_=desktop.geometry(desktop.wait("CryptoWallet")[0])
                low,high=public_tab_bands()["wallet"]
                present=any(r[11].lower().strip("·.,:")==network.lower() and main_y+low<int(r[7])<main_y+high for r in rows)
                if account_overview_visible(rows) and not wallet_page_visible(rows) and not present:break
                click(network,top=True,button=2)
                time.sleep(.15)
            else:raise RuntimeError("Middle click did not close the selected wallet tab")
    return result

def scroll_public(button, count=5):
    if button not in (4,5):raise RuntimeError("Only owned workspace scrolling is permitted")
    if desktop.secret_window():raise PrivateWindowVisible("Refusing public scroll while a private prompt is visible")
    window,_=desktop.wait("CryptoWallet");x,y,w,h=desktop.geometry(window)
    mod.T.XTestFakeMotionEvent(desktop.d,-1,x+w-22,y+h//2,0)
    for _ in range(count):
        mod.T.XTestFakeButtonEvent(desktop.d,button,1,0)
        mod.T.XTestFakeButtonEvent(desktop.d,button,0,0)
    mod.X.XFlush(desktop.d)
    time.sleep(.25)

def verify_window_icon():
    # Read only this public window's static icon property, never private pixels.
    desktop.grab_server()
    try:
        if desktop.secret_window():raise PrivateWindowVisible("Unexpected private prompt during application icon check")
        window,_=desktop.wait("CryptoWallet")
        actual,format,count,remaining,data=C.c_ulong(),C.c_int(),C.c_ulong(),C.c_ulong(),C.c_void_p()
        atom=mod.X.XInternAtom(desktop.d,b"_NET_WM_ICON",0)
        status=mod.X.XGetWindowProperty(desktop.d,window,atom,0,16386,0,6,C.byref(actual),C.byref(format),C.byref(count),C.byref(remaining),C.byref(data))
        try:
            if status or actual.value!=6 or format.value!=32 or count.value!=16386 or remaining.value or not data.value:raise RuntimeError("Public application icon property is missing or malformed")
            values=C.cast(data,C.POINTER(C.c_ulong))
            expected=Image.open(ROOT/"internal/branding/window-icon.png").convert("RGBA")
            pixels=[(a<<24)|(r<<16)|(g<<8)|b for r,g,b,a in expected.getdata()]
            # Xlib stores 32-bit CARDINALs in native unsigned longs; some
            # backends sign-extend the upper 32 bits on 64-bit systems.
            observed=[value&0xffffffff for value in values[2:16386]]
            if (values[0],values[1])!=(128,128) or observed!=pixels:
                mismatches=[index for index,(a,b) in enumerate(zip(observed,pixels)) if a!=b]
                report["staticIconMismatch"]={"count":len(mismatches),"first":[[i,observed[i],pixels[i]] for i in mismatches[:8]]}
                raise RuntimeError("Public application icon differs from its embedded 128px PNG")
            report["mainWindowIcon"]={"dimensions":[128,128],"matchesEmbeddedPNG":True}
        finally:
            if data.value:mod.X.XFree(data)
    finally:
        desktop.ungrab_server()

def longest_network_label_bounds(rows,left,right,row_top):
    # The full reviewed adapter name must actually fit in the Network column;
    # a visible HyperCore prefix cannot certify an ellipsized/hidden suffix.
    matches=address_phrase_bounds("HyperCore Mainnet spot",rows)
    for prefix in address_phrase_bounds("HyperCore Mainnet",rows):
        for row in rows:
            if row[11].lower()!="spot":continue
            xx,yy,ww,hh=(int(row[index]) for index in (6,7,8,9))
            if ww>0 and 8<=hh<=36 and 0<=xx-prefix[2]<=max(40,(prefix[3]-prefix[1])*3) and abs(yy+hh//2-(prefix[1]+prefix[3])//2)<=6:
                matches.append((prefix[0],min(prefix[1],yy),xx+ww,max(prefix[3],yy+hh)))
    return [box for box in matches if left<=box[0]<box[2]<=right and abs(box[1]-row_top)<=6 and box[3]-box[1]<=36]

def overview_layout():
    stage("Verify complete default 18px overview without vertical scrolling")
    expected={"ethereum","near","hyperevm","hypercore","aptos","base","arbitrum","ton","bitcoin"}
    samples=[]
    report["overviewPositionSamples"]=samples
    def positions():
        rows,_,bounds=public_rows(with_picture=True,with_geometry=True)
        x,y,w,h=bounds
        headers=[r for r in rows if r[11].lower()=="network" and x+20<int(r[6])<x+400 and int(r[7])>y+145]
        if len(headers)!=1:
            if len(samples)<64:samples.append({"window":list(bounds),"headerCount":len(headers),"complete":False})
            return None
        columns=account_overview_headers(rows)
        if len(columns)!=1:
            if len(samples)<64:samples.append({"window":list(bounds),"headerCount":1,"columnHeaderCount":len(columns),"complete":False})
            return None
        # The native balance includes its currency ticker (for example NEAR).
        # Bind complete network labels to their measured column, so a ticker
        # can neither add a tenth row nor replace a missing actual wallet.
        left,right=columns[0][0][0]-8,columns[0][1][0]-8
        top=int(headers[0][7])+int(headers[0][9])
        candidates=[r for r in rows if r[11].lower() in expected and left<=int(r[6])<int(r[6])+int(r[8])<=right and top<int(r[7])<y+h-45]
        found={r[11].lower():int(r[7]) for r in candidates}
        longest=longest_network_label_bounds(rows,left,right,found["hypercore"]) if "hypercore" in found else []
        complete=set(found)==expected and len(candidates)==len(expected) and len(longest)==1
        if len(samples)<64:samples.append({"window":list(bounds),"headerCount":1,"networkColumn":[left,right],"longestNetworkLabel":[list(box) for box in longest],"candidates":[{"network":r[11].lower(),"box":[int(r[index]) for index in (6,7,8,9)]} for r in candidates],"rows":dict(found),"rowCount":len(candidates),"complete":complete})
        return (found,bounds) if complete else None
    previous=None
    stable=0
    def settled_positions():
        nonlocal previous,stable
        current=positions()
        if current is None:
            previous,stable=None,0
            return None
        stable=stable+1 if current==previous else 1
        previous=current
        return current if stable>=3 else None
    # Price/balance observations can settle the initial inline status line by
    # one pixel. Establish three complete unchanged no-wheel frames first;
    # the subsequent wheel comparison remains exact, including window bounds.
    before,bounds=wait(settled_positions)
    scroll_public(5,8)
    after,after_bounds=wait(positions)
    report["overviewWheelPositions"]={"before":before,"after":after,"beforeWindow":list(bounds),"afterWindow":list(after_bounds),"delta":{key:after[key]-before[key] for key in before}}
    if before!=after or bounds!=after_bounds:raise RuntimeError("Default nine-wallet overview moved after vertical wheel input")
    x,y,w,h=bounds
    if x<0 or y<0 or x+w>1600 or y+h>1100:raise RuntimeError("Fitted main window extends outside the owned logical monitor")
    report["overviewLayout"]={"window":[w,h],"origin":[x,y],"withinOwnedDisplay":True,"visibleNetworks":len(before),"wheelStable":True,"fontSize":appearance["fontSize"]}
    passed("Default 18px overview shows all nine network rows without vertical wheel movement")

def verify_storage_location(home):
    click_settings_subtab("Wallet")
    visible=wait(lambda:(v if "Encrypted storage directory" in (v:=text()) else None))
    compact="".join(visible.split())
    if "/cryptowallet/mainnet" not in compact or "vault.lwv" not in compact:raise RuntimeError("Settings Wallet did not display its profile directory and vault filename")
    report["storageLocation"]={"directoryLabelVisible":True,"mainnetProfileSuffixVisible":True,"vaultFilenameVisible":True,"temporaryProfileFileExists":(home/"config/cryptowallet/mainnet/vault.lwv").is_file()}
    if not report["storageLocation"]["temporaryProfileFileExists"]:raise RuntimeError("Disposable profile vault was not found at its configured location")
    passed("Settings Wallet displays the encrypted profile location and vault filename")

def backup_phrase(expected,secret):
    click("Back up recovery phrase")
    desktop.wait("Back up recovery phrase",30)
    desktop.accept("Back up recovery phrase")
    desktop.wait("Confirm app password",30)
    desktop.inputs("Confirm app password",[secret])
    desktop.accept("Confirm app password")
    words=len(expected.split())
    if numbered_phrase("Back up recovery phrase",words,expected=expected)!=expected:raise RuntimeError("Authenticated backup changed the recovery phrase")
    rows=private_rows("Back up recovery phrase")
    if not any([r[11].lower() for r in rows[i:i+2]]==["copy","phrase"] and rows[i][1:5]==rows[i+1][1:5] for i in range(len(rows)-1)):raise RuntimeError("Initial backup view does not show Copy phrase without scrolling")
    window,_=desktop.wait("Back up recovery phrase");x,y,w,h=desktop.prompt_geometry("Back up recovery phrase")
    if x<0 or y<0 or x+w>1600 or y+h>1100:raise RuntimeError("Fitted recovery backup extends outside the owned logical monitor")
    desktop.park_pointer()
    before=desktop.image().crop((x,y+175,x+w,y+h-80)).tobytes()
    mod.T.XTestFakeMotionEvent(desktop.d,-1,x+w-15,y+h//2,0)
    for _ in range(8):
        mod.T.XTestFakeButtonEvent(desktop.d,5,1,0);mod.T.XTestFakeButtonEvent(desktop.d,5,0,0)
    mod.X.XFlush(desktop.d);desktop.park_pointer()
    stable=before==desktop.image().crop((x,y+175,x+w,y+h-80)).tobytes()
    del before,rows
    if not stable:raise RuntimeError("Default backup body scrolled instead of fitting its complete phrase and Copy control")
    report["backupLayout"]={"wordCount":words,"window":[w,h],"origin":[x,y],"withinOwnedDisplay":True,"copyInitiallyVisible":True,"wheelStable":True,"privatePixelsRetained":False}
    selected_phrase_word_copy(expected)
    private_click("Back up recovery phrase","Copy phrase")
    wait(lambda:clipboard().encode()==expected)
    desktop.accept("Back up recovery phrase")
    wait(lambda:not desktop.secret_window())
    if clipboard().encode()!=expected:raise RuntimeError("Explicit phrase copy was lost when its private view closed")
    passed("Authenticated numbered backup and Copy phrase fit initially without scrolling and copy only on explicit private click")

def evm_asset_button_target(symbol,rows,picture,bounds,heading_y,require_enabled=False):
    # An exact glyph alone is insufficient: the balance repeats the symbol.
    # Require an independently observed value-only Unknown balance and its bounded filled
    # button to the left. Never substitute balance text or repair OCR glyphs.
    if symbol not in ("ETH","USDT","USDC"):raise RuntimeError("Unexpected asset selector target")
    x,y,w,h=bounds
    if x<0 or y<0 or x+w>picture.width or y+h>picture.height:raise RuntimeError("Asset selector capture exceeds owned bounds")
    balances=[r for r in rows if r[11]=="Unknown" and int(r[7])>heading_y]
    found=set()
    for row in rows:
        if row[11]!=symbol:continue
        left,top,width,height=(int(row[index]) for index in (6,7,8,9))
        cx,cy=left+width//2,top+height//2
        if not (x<left and left+width<x+w and y<top-4 and top+height+4<y+h):continue
        if not any(left+width<int(balance[6])-7 and abs(cy-int(balance[7])-int(balance[9])//2)<16 for balance in balances):continue
        fill=picture.getpixel((cx,top-4))
        if fill!=palette()["button"] and (require_enabled or fill!=palette()["disabled"]):continue
        if any(picture.getpixel(point)!=fill for point in ((cx,top+height+4),(left-5,cy),(left+width+5,cy))):continue
        run_left=run_right=cx
        while run_left>x and picture.getpixel((run_left-1,top-4))==fill:run_left-=1
        while run_right<x+w-1 and picture.getpixel((run_right+1,top-4))==fill:run_right+=1
        edge_x=run_left+5
        run_top=run_bottom=top-4
        while run_top>y and picture.getpixel((edge_x,run_top-1))==fill:run_top-=1
        while run_bottom<y+h-1 and picture.getpixel((edge_x,run_bottom+1))==fill:run_bottom+=1
        if 36<=run_right-run_left+1<=180 and 30<=run_bottom-run_top+1<=70 and run_left<left and left+width<run_right and run_top<top and top+height<run_bottom:found.add((cx,cy))
    return next(iter(found)) if len(found)==1 else None

def exact_evm_contract_text(raw,expected):
    # Preserve every non-whitespace glyph. No hex whitelist, character repair
    # or expected-address substring can turn a confusable or longer identity
    # into the reviewed contract.
    candidates=[]
    for line in raw.decode("utf-8").splitlines():
        compact=re.sub(r"\s+","",line)
        candidates.extend(re.findall(r"(?<![0-9A-Za-z])0x[0-9a-fA-F]{40}(?![0-9A-Za-z])",compact))
    return [value.lower() for value in candidates]==[expected.lower()]

def evm_contract_tooltip_block(rows,picture,bounds,point):
    x,y,w,h=bounds
    if x<0 or y<0 or x+w>picture.width or y+h>picture.height:raise RuntimeError("Contract hover capture exceeds owned bounds")
    labels=[r for i,r in enumerate(rows[:-1]) if r[11]=="ERC-20" and rows[i+1][11]=="contract" and r[1:5]==rows[i+1][1:5] and point[0]-70<int(r[6])<point[0]+710 and max(y+145,point[1]-190)<int(r[7])<point[1]-20]
    if len(labels)!=1:return None
    label=labels[0]
    sample_x,sample_y=int(label[6])+10,int(label[7])-4
    fill=palette()["chrome"]
    if not (x<sample_x<x+w and y<sample_y<y+h) or picture.getpixel((sample_x,sample_y))!=fill:return None
    left=right=sample_x
    while left>x and picture.getpixel((left-1,sample_y))==fill:left-=1
    while right<x+w-1 and picture.getpixel((right+1,sample_y))==fill:right+=1
    edge_x=left+5
    top=bottom=sample_y
    while top>y and picture.getpixel((edge_x,top-1))==fill:top-=1
    while bottom<y+h-1 and picture.getpixel((edge_x,bottom+1))==fill:bottom+=1
    if not (100<=right-left+1<=710 and 35<=bottom-top+1<=140):return None
    box=(left,top,right+1,bottom+1)
    return picture.crop(box).convert("L"),box

def evm_contract_address_line(picture):
    # This receives only the immutable, label/fill-bounded public tooltip.
    # Separate its two real ink lines, without looking for expected glyphs or
    # trimming a prefix/suffix that might change the displayed identity.
    if picture.mode!="L" or not (100<=picture.width<=710 and 35<=picture.height<=140):return None
    if appearance["theme"] not in ("light","dark"):return None
    fill=Image.new("RGB",(1,1),palette()["chrome"]).convert("L").getpixel((0,0))
    if any(picture.getpixel(point)!=fill for point in ((picture.width//2,2),(picture.width//2,picture.height-3))):return None
    gray=ImageOps.invert(picture) if appearance["theme"]=="dark" else picture
    ink=[]
    for yy in range(1,gray.height-1):
        columns=[xx for xx in range(1,gray.width-1) if gray.getpixel((xx,yy))<160]
        if columns:ink.append((yy,min(columns),max(columns)))
    groups=[]
    for row in ink:
        if not groups or row[0]!=groups[-1][-1][0]+1:groups.append([])
        groups[-1].append(row)
    if len(groups)!=2:return None
    if any(not (8<=len(group)<=30) for group in groups):return None
    if not (4<=groups[1][0][0]-groups[0][-1][0]-1<=30):return None
    if any(left<8 or right>=gray.width-8 for _,left,right in ink):return None
    top,bottom=groups[1][0][0]-4,groups[1][-1][0]+5
    if top<=groups[0][-1][0] or bottom>=gray.height-1:return None
    box=(8,top,gray.width-8,bottom)
    return gray.crop(box),box

def evm_dotted_zero_structure(line):
    # DejaVu Sans Mono's zero has a detached central dot inside a complete
    # ring. Capital O does not. Independently require that observed structure
    # before the additional mono-font decoder: OCR alone can turn Ox into 0x.
    # Hollow/slashed/ambiguous zero fonts cannot use this fallback.
    if line.mode!="L" or not (84<=line.width<=694 and 16<=line.height<=40):return False,0
    ink={(xx,yy) for yy in range(line.height) for xx in range(line.width) if line.getpixel((xx,yy))<160}
    if not ink or len(ink)>12000:return False,0
    columns=sorted({xx for xx,_ in ink})
    spans=[]
    for xx in columns:
        if not spans or xx!=spans[-1][-1]+1:spans.append([])
        spans[-1].append(xx)
    if len(spans)>64:return False,0
    def dotted(span):
        left,right=span[0],span[-1]
        glyph={(xx,yy) for xx,yy in ink if left<=xx<=right}
        top=min(yy for _,yy in glyph);bottom=max(yy for _,yy in glyph)
        if not (2<=left and 5<=right-left+1<=24 and 8<=bottom-top+1<=30 and top>=2 and bottom<line.height-2):return False
        if right+2>=line.width:return False
        components=[]
        remaining=set(glyph)
        while remaining:
            if len(components)>=2:return False
            pending=[remaining.pop()];component=set(pending)
            while pending:
                xx,yy=pending.pop()
                for neighbour in ((xx-1,yy),(xx+1,yy),(xx,yy-1),(xx,yy+1)):
                    if neighbour in remaining:
                        remaining.remove(neighbour);component.add(neighbour);pending.append(neighbour)
            components.append(component)
        if len(components)!=2:return False
        ring,dot=sorted(components,key=len,reverse=True)
        if not (1<=len(dot)<=16 and len(ring)>=20):return False
        if any(not (left+2<=xx<=right-2 and top+2<=yy<=bottom-2) for xx,yy in dot):return False
        if max(xx for xx,_ in dot)-min(xx for xx,_ in dot)>3 or max(yy for _,yy in dot)-min(yy for _,yy in dot)>3:return False
        # The outside background must not reach the detached dot's neighbours.
        outside={(left-1,top-1)};pending=list(outside)
        while pending:
            xx,yy=pending.pop()
            for neighbour in ((xx-1,yy),(xx+1,yy),(xx,yy-1),(xx,yy+1)):
                nx,ny=neighbour
                if left-1<=nx<=right+1 and top-1<=ny<=bottom+1 and neighbour not in glyph and neighbour not in outside:
                    outside.add(neighbour);pending.append(neighbour)
        return not any((xx+dx,yy+dy) in outside for xx,yy in dot for dx,dy in ((-1,0),(1,0),(0,-1),(0,1)))
    observed=[dotted(span) for span in spans]
    return observed[0],sum(observed[1:])

def decode_evm_contract_tooltip(picture,expected,deadline):
    if picture.mode!="L" or not (100<=picture.width<=710 and 35<=picture.height<=140):return False
    line=evm_contract_address_line(picture)
    dotted,other_dots=evm_dotted_zero_structure(line[0]) if line else (False,0)
    report["ethereumContractLine"]={"twoCompleteInkLines":line is not None,"dottedZeroPrefix":dotted,"otherDottedZeroGlyphs":other_dots}
    # In a dotted-zero font an initial hollow O cannot be reinterpreted by
    # any of the baseline OCR modes either. Other observed zero glyphs supply
    # the font-shape evidence independently of the expected address text.
    if other_dots and not dotted:return False
    # Preserve the original bounded two-line observations. The one added path
    # uses a whole single line and an independently disambiguated zero glyph.
    observations=[("block",picture,scale,psm) for scale,psm in ((1,6),(3,6),(1,7),(3,7))]
    if dotted:observations.append(("line",line[0],4,7))
    for region,crop,scale,psm in observations:
        remaining=deadline-time.monotonic()
        if remaining<=0:return False
        data=io.BytesIO()
        ImageOps.expand(crop.resize((crop.width*scale,crop.height*scale),Image.Resampling.LANCZOS),border=12 if region=="block" else 12*scale,fill=255).save(data,format="PNG")
        raw=subprocess.check_output(["tesseract","stdin","stdout","--psm",str(psm)],input=data.getvalue(),stderr=subprocess.DEVNULL,timeout=min(10,remaining))
        compact="".join(raw.decode("utf-8",errors="replace").split())
        matched=compact.lower()==expected.lower() if region=="line" else exact_evm_contract_text(raw,expected)
        report.setdefault("ethereumContractOCR",[]).append({"region":region,"scale":scale,"psm":psm,"matched":matched,"recognizedBytes":len(compact.encode()),"recognizedSHA256":hashlib.sha256(compact.encode()).hexdigest()})
        if matched:return True
    return False

def verify_evm_public_contract(point,contract,deadline):
    last=None
    while time.monotonic()<deadline:
        rows,picture,bounds=public_rows(with_picture=True,with_geometry=True)
        captured=evm_contract_tooltip_block(rows,picture,bounds,point)
        if captured:
            crop,box=captured
            last=(crop,box,bounds)
            report["ethereumContractPublicRegion"]={"bounds":list(box),"size":list(crop.size)}
            if decode_evm_contract_tooltip(crop,contract,deadline):return last
        time.sleep(min(.15,max(0,deadline-time.monotonic())))
    if last:
        # Already classified/captured under the same public X11 guard and
        # bounded by the exact public label and complete tooltip fill.
        path=REPORTS/(args.report_name+"-evm-public-contract.png")
        last[0].save(path)
        report["ethereumContractPublicRegion"]["failureArtifact"]=path.name
        report["ethereumContractPublicRegion"]["failureArtifactSHA256"]=hashlib.sha256(path.read_bytes()).hexdigest()
    return None

def public_decimal_cell(rows,picture,bounds,row_y,expected):
    headers=[row for row in rows if row[11]=="Decimals" and int(row[7])<row_y]
    if len(headers)!=1:raise RuntimeError("Unique asset precision column was not observed")
    left=int(headers[0][6])-8
    x,y,w,h=bounds
    box=(left,row_y-23,min(left+145,x+w-1),row_y+23)
    if box[0]<x or box[1]<y or box[3]>y+h:raise RuntimeError("Asset precision cell exceeds owned public bounds")
    cell=picture.crop(box).convert("L")
    for scale in (1,3):
        data=io.BytesIO();ImageOps.expand(cell.resize((cell.width*scale,cell.height*scale),Image.Resampling.LANCZOS),border=12,fill=255).save(data,format="PNG")
        raw=subprocess.check_output(["tesseract","stdin","stdout","--psm","7"],input=data.getvalue(),stderr=subprocess.DEVNULL,timeout=10)
        if raw.decode().strip()==expected:return True
    return False

def send_amount_geometry(rows,picture,bounds,value_text="1.25"):
    # Public-only pixel helper. The caller uses public_rows' existing atomic
    # private-window guard; no DOM, injected script or private capture is used.
    x,y,w,h=bounds
    if picture.mode!="RGB" or min(x,y)<0 or w<300 or h<200 or x+w>picture.width or y+h>picture.height:
        raise RuntimeError("Amount/Max observation exceeds owned public bounds")
    labels={word:[row for row in rows if row[11]==word and x+15<=int(row[6])<x+w-15 and y+145<int(row[7])<y+h-50] for word in ("Amount",value_text,"Max")}
    if any(len(found)!=1 for found in labels.values()):raise RuntimeError("Amount/Max public labels are not unique")
    amount,value,maximum=(labels[word][0] for word in ("Amount",value_text,"Max"))
    box=lambda row:tuple(int(row[index]) for index in (6,7,8,9))
    ax,ay,aw,ah=box(amount);vx,vy,vw,vh=box(value);mx,my,mw,mh=box(maximum)
    if not (ax<=vx<vx+vw<mx and 12<=vy-(ay+ah)<=40 and abs((vy+vh/2)-(my+mh/2))<=5):
        raise RuntimeError("Max is not beside the Amount input")
    colors=(palette()["border"],palette()["primary"],palette()["error"])
    disabled_border=tuple(round(.45*a+.55*b) for a,b in zip(palette()["border"],palette()["surface"]))
    outlined=lambda xx,yy:(any(max(abs(a-b) for a,b in zip(picture.getpixel((xx,yy)),wanted))<=3 for wanted in colors)
                           or max(abs(a-b) for a,b in zip(picture.getpixel((xx,yy)),disabled_border))<=1)
    cy=round((vy+vh/2+my+mh/2)/2)
    edges=[]
    for xx in range(max(x+5,ax-4),x+w-10):
        if all(outlined(xx,cy+dy) for dy in (-2,0,2)):
            if not edges or xx>edges[-1][-1]+1:edges.append([])
            edges[-1].append(xx)
    lines=[span[0] for span in edges if len(span)<=3]
    left=[xx for xx in lines if abs(xx-ax)<=4]
    middle=[xx for xx in lines if vx+vw+6<xx<mx-4]
    right=[xx for xx in lines if mx+mw+5<xx<mx+mw+35]
    if len(left)!=1 or len(middle)!=2 or len(right)!=1 or not 5<=middle[1]-middle[0]<=20:
        raise RuntimeError("Amount input and Max button outlines are not independent")
    def rectangle(left,right,glyph_top,glyph_bottom):
        samples=[left+8,left+(right-left)//3,left+2*(right-left)//3,right-8]
        full=lambda yy:all(outlined(xx,yy) for xx in samples)
        tops=[yy for yy in range(max(y+145,glyph_top-25),glyph_top-1) if full(yy)]
        bottoms=[yy for yy in range(glyph_bottom+1,min(y+h-32,glyph_bottom+26)) if full(yy)]
        if len(tops)!=1 or len(bottoms)!=1 or not 36<=bottoms[0]-tops[0]<=65:
            raise RuntimeError("Amount/Max control outline is incomplete")
        return [left,tops[0],right,bottoms[0]]
    field=rectangle(left[0],middle[0],vy,vy+vh)
    button=rectangle(middle[1],right[0],my,my+mh)
    if abs(field[3]-button[3])>2 or abs((field[3]-field[1])-(button[3]-button[1]))>4:
        raise RuntimeError("Max and Amount input bottom edges are not aligned")
    return {"input":field,"max":button,"bottomDifference":abs(field[3]-button[3]),"sameRow":True}

def click_disabled_max():
    # A disabled label is legitimately absent from ordinary OCR. Re-observe
    # its actual low-opacity glyph through the existing contrast path, then
    # require the complete input/button borders and disabled fill before input.
    rows,picture,bounds=public_rows(contrast=True,with_picture=True,with_geometry=True)
    measured=send_amount_geometry(rows,picture,bounds)
    rect=measured["max"]
    if any(max(abs(a-b) for a,b in zip(picture.getpixel(point),palette()["disabled"]))>2
           for point in ((rect[0]+6,rect[1]+6),(rect[2]-6,rect[1]+6),(rect[0]+6,rect[3]-6),(rect[2]-6,rect[3]-6))):
        raise RuntimeError("Max was not visibly disabled with an empty recipient")
    if desktop.secret_window():raise PrivateWindowVisible("Refusing disabled Max input while a private prompt is visible")
    window,_=desktop.wait("CryptoWallet")
    if desktop.geometry(window)!=bounds:raise RuntimeError("Public Max window moved after its fresh capture")
    desktop.focus(window)
    desktop.click((rect[0]+rect[2])//2,(rect[1]+rect[3])//2)
    desktop.park_pointer();time.sleep(.3)
    after_rows,after_picture,after_bounds=public_rows(contrast=True,with_picture=True,with_geometry=True)
    after=send_amount_geometry(after_rows,after_picture,after_bounds)
    if after_bounds!=bounds or after["input"]!=measured["input"] or after["max"]!=measured["max"]:
        raise RuntimeError("Disabled Max changed its amount form or geometry")
    measured["afterClick"]=after
    return measured

def public_words_position(words, rows=None):
    wanted=[word.lower() for word in words.split()]
    rows=public_rows() if rows is None else rows
    for index,row in enumerate(rows):
        segment=rows[index:index+len(wanted)]
        if [r[11].lower().strip("·.,:") for r in segment]!=wanted or not all(r[1:5]==row[1:5] for r in segment):continue
        left=int(segment[0][6]);right=int(segment[-1][6])+int(segment[-1][8])
        return (left+right)//2,int(row[7])+int(row[9])//2
    return None

def near_native_token_row(rows,bounds):
    # Require the actual native row inside NEAR's three-column asset table.
    # A NEAR label in tabs/headings or an unrelated Unknown cannot pass. This
    # offline mode has installed no token policy, so additional rows also fail.
    x,y,w,h=bounds
    if x<0 or y<0 or x+w>1600 or y+h>1100 or w<300 or h<200:
        raise RuntimeError("NEAR token table exceeds the owned display")
    content=[row for row in rows if x<=int(row[6]) and int(row[6])+int(row[8])<=x+w and y+145<int(row[7]) and int(row[7])+int(row[9])<y+h-31]
    heading=public_words_position("Assets on NEAR mainnet",content)
    tracking=public_words_position("Track new token",content)
    if not heading or not tracking or heading[1]>=tracking[1]:return None
    columns={word:[row for row in content if row[11]==word and heading[1]<int(row[7])<tracking[1]] for word in ("Token","Balance","Decimals")}
    if any(len(matches)!=1 for matches in columns.values()):return None
    headers={word:matches[0] for word,matches in columns.items()}
    if max(int(row[7]) for row in headers.values())-min(int(row[7]) for row in headers.values())>8:return None
    if not int(headers["Token"][6])<int(headers["Balance"][6])<int(headers["Decimals"][6]):return None
    table_top=max(int(row[7])+int(row[9]) for row in headers.values())
    # OCR can classify the adjacent Track/Hide button's thin outline as a
    # tall vertical pipe whose top precedes the label. It is not an asset
    # glyph; genuine extra symbols such as SPAM must still fail this mode.
    symbols=[row for row in content if table_top<int(row[7])<tracking[1]-15 and int(headers["Token"][6])-12<=int(row[6])<int(headers["Balance"][6])-20 and int(row[8])>=6 and 8<=int(row[9])<=36]
    if len(symbols)!=1 or symbols[0][11]!="NEAR":return None
    native=symbols[0]
    cy=int(native[7])+int(native[9])//2
    balances=[row for row in content if row[11]=="Unknown" and int(headers["Balance"][6])-12<=int(row[6])<int(headers["Decimals"][6])-15 and abs(int(row[7])+int(row[9])//2-cy)<=12]
    return cy if len(balances)==1 else None

def wait_near_token_import_failure(seconds=45):
    deadline=time.monotonic()+seconds
    while time.monotonic()<deadline:
        if app is not None and app.poll() is not None:
            raise RuntimeError("Owned wallet exited during offline NEAR token inspection")
        if desktop.dialog_title("Operation failed"):
            acknowledge_error(("NETWORK_UNAVAILABLE",),"Checking token contract",("could not be reached",))
            return
        if desktop.secret_window():
            # Escape only in our owned main window; no unexpected approval is
            # accepted or authenticated, and no private pixels are persisted.
            desktop.focus(desktop.wait("CryptoWallet")[0])
            desktop.key("Escape")
            raise RuntimeError("Offline NEAR token inspection unexpectedly requested a dialog; cancelled")
        visible=text()
        if "Prepared payment" in visible or "Original prepared token registration" in visible:
            raise RuntimeError("Read-only NEAR token inspection prepared a payment or registration")
        time.sleep(.1)
    raise RuntimeError("Offline NEAR token metadata failure was not shown within its bounded deadline")

def near_tokens():
    stage("Open NEAR native wallet before exact-contract token tracking")
    click("Account 0",top=True)
    scroll_public(4,35)
    wait_near_navigation("wallet")
    expected_address="5510e2b44cae6eb807e3e0e45d579dda058c274abcba15e5cb84636f5d1ee412"
    if request_receive_copy()!=expected_address:
        raise RuntimeError("NEAR receive address differs from the independent public BIP39 fixture")
    stage("Verify native NEAR table, precision and compact token-tracking action")
    scroll_public(4,35)
    wait(lambda:public_words_position("Track new token"))
    rows,picture,bounds=public_rows(contrast=True,with_picture=True,with_geometry=True)
    row_y=near_native_token_row(rows,bounds)
    if row_y is None or not public_decimal_cell(rows,picture,bounds,row_y,"24"):
        raise RuntimeError("Offline NEAR assets did not show only native NEAR, Unknown balance and exact 24 decimals")
    if public_words_position("Token contract account on NEAR mainnet",rows) or public_words_position("Verify and add token",rows):
        raise RuntimeError("Token tracking still exposes its inline form on the wallet page")
    passed("Actual NEAR wallet has its owned address/copy, native Unknown/24-decimal asset row and a compact Track new token action without inline fields")
    def token_dialog(value):
        click("Track new token")
        desktop.wait("Track new token",30)
        rows=private_rows("Track new token")
        if not public_words_position("Token contract account on NEAR mainnet",rows) or not public_words_position("Verify and add token",rows):
            raise RuntimeError("Track new token dialog omitted its exact-network contract input or verification action")
        desktop.inputs("Track new token",[value])
        desktop.accept("Track new token")
    stage("Open and cancel plain token tracking without requesting a password or changing assets")
    click("Track new token")
    desktop.wait("Track new token",30)
    desktop.focus(desktop.wait("Track new token")[0]);desktop.key("Escape")
    wait(lambda:not desktop.secret_window(),30)
    if not wallet_page_visible():raise RuntimeError("Cancelling token tracking left the wallet page")
    passed("Track new token uses an ordinary cancellable in-window contract-entry dialog")
    stage("Reject a URL as a NEAR token contract before any private approval")
    token_dialog("https://invalid.near")
    acknowledge_error(("REQUEST_DENIED",),"Track token",("Enter the exact NEAR token contract account",))
    if desktop.secret_window():raise RuntimeError("Invalid NEAR token URL opened a private approval")
    passed("Actual token popup rejects a URL with actionable contract-account feedback and no approval dialog")
    stage("Request real offline metadata for an exact NEAR contract without fabricating an import")
    token_dialog("wrap.near")
    wait_near_token_import_failure()
    scroll_public(4,35)
    rows,picture,bounds=public_rows(contrast=True,with_picture=True,with_geometry=True)
    row_y=near_native_token_row(rows,bounds)
    if row_y is None or not public_decimal_cell(rows,picture,bounds,row_y,"24"):
        raise RuntimeError("Failed offline token inspection installed an asset or corrupted native NEAR precision/balance")
    if request_receive_copy()!=expected_address:
        raise RuntimeError("Failed token import changed the owned NEAR receive address")
    report["nearTokenPresentation"]={"network":"near-mainnet","assets":["NEAR"],"decimals":[24],"receiveAddressSHA256":hashlib.sha256(expected_address.encode()).hexdigest(),"invalidSelectorRejected":True,"offlineContract":"wrap.near","offlineMetadataFailure":True,"tokenInstalled":False,"preparedOrSent":False}
    passed("A real offline NEAR token metadata request fails honestly without installing a token, inventing a balance, changing the owned address or requesting spending approval")
    stage("Verify ordinary native NEAR Send units before staking")
    click("Send")
    wait(lambda:"Amount (1 means 1 NEAR)" in text())
    if desktop.secret_window() or "Prepared payment" in text():
        raise RuntimeError("Opening ordinary NEAR Send requested approval or prepared a payment")
    click("Send")
    wait(lambda:"Recipient address" not in text())
    passed("Native NEAR Send retains whole-NEAR units and remains an unprepared ordinary form")
    staking_page()

def scroll_to_public_words(words, contrast=False):
    for _ in range(12):
        position=public_words_position(words,public_rows(contrast=contrast))
        if position:return position
        scroll_public(5,3)
    raise RuntimeError("Expected staking control or disclosure missing: "+words)

def action_row_targets(rows,labels):
    # Static action labels supply geometry only. Require each full phrase on
    # one baseline, then one unique complete set on Send's actual row.
    candidates={}
    for label in labels:
        words=label.lower().split();found=[]
        for i,row in enumerate(rows):
            segment=rows[i:i+len(words)]
            if len(segment)!=len(words) or [r[11].lower().strip("·.,:") for r in segment]!=words:continue
            boxes=[tuple(int(r[index]) for index in (6,7,8,9)) for r in segment]
            if max(box[1]+box[3] for box in boxes)-min(box[1] for box in boxes)>36:continue
            if any(box[2]<=0 or not 8<=box[3]<=36 for box in boxes):continue
            if any(not 0<=right[0]-(left[0]+left[2])<=60 for left,right in zip(boxes,boxes[1:])):continue
            found.append(((boxes[0][0]+boxes[-1][0]+boxes[-1][2])//2,round(sum(box[1]+box[3]/2 for box in boxes)/len(boxes))))
        candidates[label]=found
    sets=[]
    for send in candidates.get("Send",[]):
        match={label:[point for point in candidates[label] if abs(point[1]-send[1])<=8] for label in labels}
        if all(len(points)==1 for points in match.values()):sets.append({label:points[0] for label,points in match.items()})
    if len(sets)!=1:raise RuntimeError("Wallet actions were not uniquely visible on one row")
    if any(row[11].lower().strip(".,:") in ("receive","qr") and abs(int(row[7])+int(row[9])//2-sets[0]["Send"][1])<=8 for row in rows):
        raise RuntimeError("Wallet action row retained a removed Receive/Save QR control")
    return sets[0]

def account_header_observation(rows,picture,geometry):
    x,y,w,h=geometry
    icons=utility_icon_targets(rows,picture,geometry)
    count=[]
    for first,second in zip(rows,rows[1:]):
        if first[11]=="9" and second[11]=="networks" and abs(int(first[7])-int(second[7]))<=6:
            box=(int(first[6]),int(first[7]),int(second[6])+int(second[8]),max(int(first[7])+int(first[9]),int(second[7])+int(second[9])))
            if x<box[0]<box[2]<icons["Exchange"][0] and y<box[1]<box[3]<y+77:count.append(box)
    if len(count)!=1:raise RuntimeError("Nine-network count was not uniquely visible before Exchange")
    return {"networkCount":list(count[0]),"icons":{key:list(value) for key,value in icons.items()}}

def table_refresh_target(rows,picture,geometry):
    if not account_overview_visible(rows):raise RuntimeError("Refresh observation left the account table")
    x,y,w,h=geometry
    headers=address_phrase_bounds("Receive address",rows)
    headers=[box for box in headers if x<box[0]<box[2]<x+w and y+145<box[1]<box[3]<y+h-32]
    if len(headers)!=1:raise RuntimeError("Account table receive header was not unique")
    box=headers[0];cy=(box[1]+box[3])//2
    controls=public_icon_rectangles(picture,(box[2]+8,max(y,cy-33),x+w-12,min(y+h-31,cy+34)))
    controls=[rect for rect in controls if abs((rect[1]+rect[3])//2-cy)<=12]
    if len(controls)!=1:raise RuntimeError("Account table Refresh icon was not uniquely complete")
    rect=controls[0]
    return ((rect[0]+rect[2])//2,(rect[1]+rect[3])//2),rect

def public_tab_bands():
    # The owned desktop fixture is wider than the responsive breakpoint. Its
    # selected public font size determines the tab buttons' CSS line box,
    # padding and borders. Keep the three row bands disjoint at every offered
    # size; a wallet label on another row can never authorize its child tab.
    font=appearance.get("fontSize",18)
    account_height=int(max(43,font*1.25+22)+10+.999)
    wallet_height=int(max(39,font*1.25+16)+7+.999)
    root_end=77+account_height
    account_end=root_end+account_height
    return {"root":(77,root_end),"group":(root_end,account_end),"wallet":(account_end,account_end+wallet_height)}

def wallet_child_tab_observation(rows,geometry,label="Ethereum"):
    x,y,w,h=geometry
    # Only an observed public header band is admitted; content headings and
    # table rows cannot provide a main or child tab. Exact parent labels have
    # their separate account row, while a wallet must occupy the lower row.
    bands=public_tab_bands()
    main=[row for row in rows if y+77<int(row[7])<y+bands["group"][1]]
    child=[row for row in rows if y+bands["wallet"][0]<=int(row[7])<y+bands["wallet"][1]]
    if any(row[11]==label for row in main):raise RuntimeError("Wallet still occupies the account tab row")
    wallets=[row for row in child if row[11]==label]
    if len(wallets)!=1:raise RuntimeError("Wallet child tab was not uniquely visible below its account")
    return {"mainRowContainsWallet":False,"walletBaseline":int(wallets[0][7]),"walletTabsForSelectedGroup":1}

def public_label_boxes(label,rows):
    # Exact public lexical labels may span OCR blocks. A punctuation-only
    # separator such as the tab's middle dot carries no spelling authority.
    normalize=lambda value:value.lower().strip("·.,:;()[]")
    wanted=[word for item in label.split() if (word:=normalize(item))]
    observed=[row for row in rows if len(row)==12 and normalize(row[11])]
    found=[]
    for i in range(len(observed)-len(wanted)+1):
        segment=observed[i:i+len(wanted)]
        if [normalize(row[11]) for row in segment]!=wanted:continue
        boxes=[tuple(int(row[index]) for index in (6,7,8,9)) for row in segment]
        if any(width<=0 or not 8<=height<=36 for _,_,width,height in boxes):continue
        if any(not 0<=b[0]-a[0]-a[2]<=60 or abs(b[1]+b[3]//2-a[1]-a[3]//2)>6 for a,b in zip(boxes,boxes[1:])):continue
        found.append((boxes[0][0],min(box[1] for box in boxes),boxes[-1][0]+boxes[-1][2],max(box[1]+box[3] for box in boxes)))
    return found

def account_add_target(rows,picture,geometry):
    x,y,w,h=geometry
    # Creation belongs to the selected wallet's management page. The exact
    # visible text supplies its target; an old tab-row + or a utility icon
    # cannot supply authority for this action.
    controls=[box for box in public_label_boxes("Add deterministic account",rows)
              if x+12<box[0]<box[2]<x+w-12 and y+201<box[1]<box[3]<y+h-31]
    if len(controls)!=1:raise RuntimeError("Add deterministic account button was not uniquely visible on the wallet main page")
    rect=controls[0]
    return ((rect[0]+rect[2])//2,(rect[1]+rect[3])//2),rect

def add_next_account(expected_title):
    click("Main wallet",top=True);scroll_public(4,35)
    rows,picture,bounds=public_rows(with_picture=True,with_geometry=True)
    point,rect=account_add_target(rows,picture,bounds)
    if desktop.secret_window():raise PrivateWindowVisible("Unexpected dialog before adding a deterministic account")
    if desktop.geometry(desktop.wait("CryptoWallet")[0])!=bounds:raise RuntimeError("Wallet main page moved before account creation input")
    desktop.click(*point);desktop.park_pointer()
    desktop.wait("Add deterministic account",30)
    expected_index=int(expected_title.split()[-1])
    summary=" ".join(row[11] for row in private_rows("Add deterministic account"))
    if not re.search(r"canonical account index\s+"+str(expected_index)+r"\b",summary,re.I) or not re.search(r"Wallet:\s+Main wallet\b",summary,re.I):raise RuntimeError("Account creation did not confirm Main wallet and its exact next canonical index")
    del summary
    desktop.accept("Add deterministic account")
    wait(lambda:not desktop.secret_window(),30)
    wait(lambda:public_tab_point(expected_title,"group"))
    report.setdefault("automaticAccountCreation",[]).append({"expectedTab":expected_title,"wallet":"Main wallet","labelBounds":list(rect),"exactConfirmation":True,"additionalPassword":False,"preparedOrSent":False})

def public_tab_point(title,kind,rows=None,geometry=None):
    if kind not in ("root","group","wallet"):raise RuntimeError("Unknown account tab kind")
    rows=public_rows() if rows is None else rows
    geometry=desktop.geometry(desktop.wait("CryptoWallet")[0]) if geometry is None else geometry
    x,y,w,h=geometry
    low,high=public_tab_bands()[kind]
    boxes=[box for box in public_label_boxes(title,rows) if x+12<box[0]<box[2]<x+w-12 and y+low<box[1]<box[3]<y+high]
    if len(boxes)>1:raise RuntimeError("Tab name was ambiguous within its owning row")
    return ((boxes[0][0]+boxes[0][2])//2,(boxes[0][1]+boxes[0][3])//2) if boxes else None

def public_tab_crop_bounds(picture,geometry,kind):
    x,y,w,h=geometry
    if kind not in ("root","group","wallet"):raise RuntimeError("Unknown account tab kind")
    if picture.mode!="RGB" or min(x,y)<0 or w<300 or h<200 or x+w>picture.width or y+h>picture.height:
        raise RuntimeError("Tab OCR bounds exceed the owned public capture")
    low,high=public_tab_bands()[kind]
    bounds=(x+12,y+low+6,x+w-12,y+high-4)
    if not y<bounds[1]<bounds[3]<y+h-31:raise RuntimeError("Tab OCR band is outside the owned public window")
    return bounds

def public_tab_ocr_rows(picture,geometry,kind,contrast=False):
    # Retry OCR only on this tab row in the same immutable, guarded frame.
    # A new OCR segmentation cannot move text from another row into this one.
    left,top,right,bottom=public_tab_crop_bounds(picture,geometry,kind)
    crop=picture.crop((left,top,right,bottom)).convert("L")
    if appearance["theme"]=="dark":crop=ImageOps.invert(crop)
    if contrast:crop=ImageOps.autocontrast(crop).point(lambda value:0 if value<160 else 255)
    data=io.BytesIO()
    ImageOps.expand(crop.resize((crop.width*4,crop.height*4),Image.Resampling.LANCZOS),border=12,fill=255).save(data,format="PNG")
    raw=subprocess.check_output(["tesseract","stdin","stdout","--psm","11" if contrast else "6","tsv"],input=data.getvalue(),stderr=subprocess.DEVNULL,timeout=20)
    rows=[]
    for line in raw.decode().splitlines()[1:]:
        fields=line.split("\t")
        if len(fields)!=12 or not fields[11].strip():continue
        xx,yy,width,height=(int(fields[index]) for index in (6,7,8,9))
        fields[6:10]=[str(left+(xx-12)//4),str(top+(yy-12)//4),str((width+3)//4),str((height+3)//4)]
        rows.append(fields)
    return rows

def public_tab_static_rows(rows,geometry):
    x,y,w,h=geometry
    end=public_tab_bands()["group"][1]
    result=[]
    for row in rows:
        word=row[11].strip("·.,:;()[]")
        if len(word)>48 or word.casefold() not in ("account","main","wallet","imported") and not re.fullmatch(r"[0-9]+|[OoIl]",word):continue
        xx,yy,width,height=(int(row[index]) for index in (6,7,8,9))
        if x<xx<xx+width<x+w and y+77<yy<yy+height<y+end:
            result.append({"word":row[11],"box":[xx,yy,width,height]})
    return result[:64]

def verify_public_tab_frame(bounds):
    if desktop.secret_window():raise PrivateWindowVisible("Unexpected dialog before public tab input or diagnostics")
    window,_=desktop.wait("CryptoWallet")
    if desktop.geometry(window)!=bounds:raise RuntimeError("Public tab window moved before input or diagnostics")
    return window

def click_public_tab(title,kind,button=1):
    # Tesseract can assign Account and its isolated index to different OCR
    # blocks. Match their exact spelling and measured common baseline inside
    # only that tab's owning row, independently of OCR block segmentation.
    for attempt in range(12):
        rows,picture,bounds=public_rows(with_picture=True,with_geometry=True)
        verify_public_tab_frame(bounds)
        point=public_tab_point(title,kind,rows,bounds)
        if not point and attempt in (0,3,6,9,11):
            observations=[{"mode":"full-view","labels":public_tab_static_rows(rows,bounds)}]
            for contrast in (False,True):
                retry_rows=public_tab_ocr_rows(picture,bounds,kind,contrast)
                observations.append({"mode":"row-4x-contrast" if contrast else "row-4x","labels":public_tab_static_rows(retry_rows,bounds)})
                point=public_tab_point(title,kind,retry_rows,bounds)
                if point:break
            report.setdefault("tabNavigationOCR",[]).append({"title":title,"kind":kind,"attempt":attempt,"window":list(bounds),"matched":point is not None,"observations":observations})
        if point:
            window=verify_public_tab_frame(bounds)
            desktop.focus(window)
            clicked_at=time.monotonic()
            desktop.click(*point,button=button);desktop.park_pointer();time.sleep(.25)
            return clicked_at
        time.sleep(.15)
    # Only the public header/root/account navigation is retained. The same
    # before/after private-window and geometry guards remain mandatory.
    verify_public_tab_frame(bounds)
    x,y,w,h=bounds
    public_tab_crop_bounds(picture,bounds,"group")
    path=REPORTS/(args.report_name+"-public-navigation.png")
    temporary=path.with_suffix(".png.tmp")
    try:
        picture.crop((x,y,x+w,y+public_tab_bands()["group"][1])).save(temporary,format="PNG")
        verify_public_tab_frame(bounds)
        temporary.replace(path)
    finally:
        temporary.unlink(missing_ok=True)
    report["publicNavigationFailureImage"]=path.name
    raise RuntimeError("Public native tab not found: "+title)

def show_account_zero_overview():
    # Creation/restoration can finish with the index in a separate OCR block.
    # Use the same exact owning-row and guarded crop retry as normal tab input,
    # then independently observe the complete overview before setup passes.
    stage("Open verified Account 0 overview after wallet setup")
    click_public_tab("Account 0","group")
    wait(account_overview_visible)

def tab_menu_targets(rows,picture,bounds,anchor):
    x,y,w,h=bounds
    if picture.mode!="RGB" or min(x,y)<0 or w<300 or h<200 or x+w>picture.width or y+h>picture.height:raise RuntimeError("Context-menu bounds exceed the owned public capture")
    bands=public_tab_bands()
    if not (x<anchor[0]<x+w and y+bands["group"][0]<anchor[1]<y+bands["wallet"][1]):raise RuntimeError("Context-menu anchor is outside the owned tab rows")
    candidates={name:[box for box in public_label_boxes(name,rows) if x<box[0]<box[2]<x+w and y<box[1]<box[3]<y+h-31 and abs(box[0]-anchor[0])<220 and -15<box[1]-anchor[1]<150] for name in ("Rename","Delete")}
    pairs=[(r,d) for r in candidates["Rename"] for d in candidates["Delete"] if abs(r[0]-d[0])<=3 and 30<=d[1]-r[1]<=65]
    if len(pairs)!=1:raise RuntimeError("Tab context menu did not have one complete ordered Rename/Delete pair")
    rename,delete=pairs[0]
    border=palette()["border"]
    near=lambda xx,yy:max(abs(a-b) for a,b in zip(picture.getpixel((xx,yy)),border))<=3
    cy=(rename[1]+rename[3])//2
    left=[xx for xx in range(max(x+1,rename[0]-35),rename[0]-7) if all(near(xx,cy+dy) for dy in (-3,0,3))]
    rects=[]
    for l in left:
        for r in range(max(delete[2]+10,l+185),min(x+w-1,l+215)):
            if not all(near(r,cy+dy) for dy in (-3,0,3)):continue
            samples=(l+10,(l+r)//2,r-10)
            tops=[yy for yy in range(max(y+1,rename[1]-28),rename[1]-3) if all(near(xx,yy) for xx in samples)]
            bottoms=[yy for yy in range(delete[3]+3,min(y+h-31,delete[3]+28)) if all(near(xx,yy) for xx in samples)]
            for top in tops:
                for bottom in bottoms:
                    # A full-width wallet-tab divider can share the menu's
                    # border colour above its real top edge. Require both
                    # uninterrupted owning sides below the rounded corners;
                    # four horizontal samples alone are not a rectangle.
                    if 85<=bottom-top<=125 and all(near(l,yy) and near(r,yy) for yy in range(top+8,bottom-7)):
                        rects.append((l,top,r,bottom))
    if len(rects)!=1:raise RuntimeError("Tab context menu complete owning outline was ambiguous or clipped")
    return {name:((box[0]+box[2])//2,(box[1]+box[3])//2) for name,box in (("Rename",rename),("Delete",delete))}

def native_tab_menu_shortcut():
    codes=[mod.X.XKeysymToKeycode(desktop.d,mod.X.XStringToKeysym(name)) for name in (b"Shift_L",b"F10")]
    if not all(codes):raise RuntimeError("Owned X11 keyboard map lacks the tab context shortcut")
    pressed=[]
    try:
        for code in codes:mod.T.XTestFakeKeyEvent(desktop.d,code,1,0);pressed.append(code)
    finally:
        for code in reversed(pressed):mod.T.XTestFakeKeyEvent(desktop.d,code,0,0)
        mod.X.XFlush(desktop.d)
    time.sleep(.15)

def open_tab_menu(title,kind,keyboard=False):
    rows,picture,bounds=public_rows(with_picture=True,with_geometry=True)
    point=public_tab_point(title,kind,rows,bounds)
    if not point:raise RuntimeError("Owned tab was not uniquely visible before context menu")
    if desktop.secret_window():raise PrivateWindowVisible("Unexpected dialog before tab context input")
    if desktop.geometry(desktop.wait("CryptoWallet")[0])!=bounds:raise RuntimeError("Tab context owner moved before input")
    desktop.focus(desktop.wait("CryptoWallet")[0])
    mod.T.XTestFakeMotionEvent(desktop.d,-1,*point,0)
    mod.T.XTestFakeButtonEvent(desktop.d,3,1,0);mod.T.XTestFakeButtonEvent(desktop.d,3,0,0);mod.X.XFlush(desktop.d)
    desktop.park_pointer();time.sleep(.2)
    # The first actual right-click focuses this specific owner. Exercise the
    # ordinary keyboard route after dismissing its first observed menu.
    if keyboard:
        rows,picture,observed=public_rows(with_picture=True,with_geometry=True)
        tab_menu_targets(rows,picture,observed,point)
        desktop.key("Escape");native_tab_menu_shortcut();desktop.park_pointer();time.sleep(.2)
    rows,picture,observed=public_rows(with_picture=True,with_geometry=True)
    if observed!=bounds:raise RuntimeError("Context-menu owner moved before menu observation")
    report.setdefault("tabMenuObservations",[]).append({"kind":kind,"keyboard":keyboard,"anchor":list(point),"window":list(observed),"actionBoxes":{name:[list(box) for box in public_label_boxes(name,rows)] for name in ("Rename","Delete")}})
    return tab_menu_targets(rows,picture,observed,point)

def rename_tab(title,kind,name,keyboard=False):
    targets=open_tab_menu(title,kind,keyboard)
    desktop.click(*targets["Rename"]);desktop.park_pointer()
    prefix="Rename "+title
    desktop.wait(prefix,30);desktop.inputs(prefix,[name]);desktop.accept(prefix)
    confirmation="Rename account group" if kind=="group" else "Rename wallet"
    desktop.wait(confirmation,30);desktop.accept(confirmation)
    wait(lambda:not desktop.secret_window(),30)
    wait(lambda:public_tab_point(name,kind))
    report.setdefault("tabRenames",[]).append({"kind":kind,"name":name,"keyboardMenu":keyboard,"exactBackendConfirmation":True,"additionalPassword":False,"preparedOrSent":False})

def delete_tab(title,kind,accept=True):
    targets=open_tab_menu(title,kind)
    desktop.click(*targets["Delete"]);desktop.park_pointer()
    confirmation="Delete account group from visible list" if kind=="group" else "Delete wallet from visible account"
    desktop.wait(confirmation,30)
    if accept:desktop.accept(confirmation)
    else:desktop.focus(desktop.wait(confirmation)[0]);desktop.key("Escape")
    wait(lambda:not desktop.secret_window(),30)
    wait(lambda:(public_tab_point(title,kind) is None) if accept else bool(public_tab_point(title,kind)))
    report.setdefault("tabArchives",[]).append({"kind":kind,"confirmed":accept,"archiveOnlyConfirmation":True,"additionalPassword":False,"preparedOrSent":False})

def recipient_input_geometry(rows,picture,bounds):
    x,y,w,h=bounds
    if picture.mode!="RGB" or min(x,y)<0 or w<300 or h<200 or x+w>picture.width or y+h>picture.height:raise RuntimeError("Recipient bounds exceed the owned public capture")
    labels=address_phrase_bounds("Recipient address",rows)
    errors=public_label_boxes("Enter a valid recipient address",rows)
    labels=[box for box in labels if x<box[0]<box[2]<x+w and y+145<box[1]<box[3]<y+h-100
            and not any(error[0]<=box[0]<box[2]<=error[2] and abs(error[1]-box[1])<=6 for error in errors)]
    if len(labels)!=1:raise RuntimeError("Recipient field label was not uniquely visible")
    label=labels[0]
    icons=public_icon_rectangles(picture,(label[2]+8,label[3]+5,x+w-15,min(y+h-32,label[3]+85)))
    icons=sorted(icons,key=lambda rect:rect[0])
    if len(icons)!=2 or abs(icons[0][3]-icons[1][3])>2:raise RuntimeError("Recipient address-book icons were not complete and aligned")
    cy=(icons[0][1]+icons[0][3])//2
    colors=(palette()["border"],palette()["primary"],palette()["error"])
    near=lambda xx,yy:any(max(abs(a-b) for a,b in zip(picture.getpixel((xx,yy)),color))<=3 for color in colors)
    left=[xx for xx in range(label[0]-3,label[0]+3) if all(near(xx,cy+dy) for dy in (-3,0,3))]
    right=[xx for xx in range(icons[0][0]-20,icons[0][0]-4) if all(near(xx,cy+dy) for dy in (-3,0,3))]
    fields=[]
    for l in left:
        for r in right:
            samples=(l+8,(l+r)//2,r-8)
            tops=[yy for yy in range(label[3]+5,cy-8) if all(near(xx,yy) for xx in samples)]
            bottoms=[yy for yy in range(cy+8,min(y+h-32,cy+38)) if all(near(xx,yy) for xx in samples)]
            for top in tops:
                for bottom in bottoms:
                    if 36<=bottom-top<=65:fields.append((l,top,r,bottom))
    if len(fields)!=1:raise RuntimeError("Recipient input complete outline was not unique")
    field=fields[0]
    if any(abs(field[3]-icon[3])>2 for icon in icons):raise RuntimeError("Recipient feedback moved address-book icons below the input")
    errors=public_label_boxes("Enter a valid recipient address",rows)
    if len(errors)!=1 or errors[0][1]<=field[3]:raise RuntimeError("Recipient validation error was not below the complete input/icon row")
    return {"input":list(field),"icons":[list(icon) for icon in icons],"bottomDifferences":[abs(field[3]-icon[3]) for icon in icons],"errorBelowRow":True}

def observe_invalid_recipient_geometry():
    # The keyboard focus ring is an extra outline, not an input boundary.
    # Blur through this fixed public heading before measuring the underlying
    # input and icon borders. This neither edits a draft nor invokes an action.
    heading=public_words_position("Send ETH")
    if not heading:raise RuntimeError("Public Send heading missing before recipient geometry")
    if desktop.secret_window():raise PrivateWindowVisible("Unexpected private dialog before recipient geometry")
    desktop.click(*heading);desktop.park_pointer();time.sleep(.15)
    rows,picture,bounds=public_rows(with_picture=True,with_geometry=True)
    return recipient_input_geometry(rows,picture,bounds)

def exchange_tab_campaign():
    stage("Open the actual Exchange page as one wallet-row tab")
    click("Exchange",top=True)
    wait(lambda:"Bybit Exchange" in text())
    point=wait(lambda:public_tab_point("Exchange","root"))
    account=wait(lambda:public_tab_point("Main wallet","root"))
    if abs(point[1]-account[1])>8 or point[0]<=account[0]:
        raise RuntimeError("Exchange tab was not beside the wallet names")
    click("Exchange",top=True)
    wait(lambda:public_tab_point("Exchange","root"))
    click("Main wallet",top=True)
    click("Account 0",top=True);wait(account_overview_visible)
    point=wait(lambda:public_tab_point("Exchange","root"))
    desktop.click(*point);desktop.park_pointer()
    wait(lambda:"Bybit Exchange" in text())
    if desktop.secret_window():raise PrivateWindowVisible("Read-only Exchange tab navigation opened a private dialog")
    passed("Header Exchange opens a unique wallet-row tab which persists across account navigation and reopens its own page")
    point=wait(lambda:public_tab_point("Exchange","root"))
    desktop.click(*point,button=2);desktop.park_pointer()
    wait(account_overview_visible)
    if public_tab_point("Exchange","root"):raise RuntimeError("Middle click did not close the Exchange tab")
    click("Exchange",top=True);wait(lambda:"Bybit Exchange" in text())
    point=wait(lambda:public_tab_point("Exchange","root"))
    desktop.click(*point);desktop.key("Tab");desktop.key("Return");desktop.park_pointer()
    wait(account_overview_visible)
    if public_tab_point("Exchange","root"):raise RuntimeError("Keyboard close did not remove the Exchange tab")
    report["exchangeTabNavigation"]={"walletRow":True,"singleTab":True,"preservedAcrossNavigation":True,"middleClose":True,"keyboardClose":True,"returnedToAccount":True,"credentialsOrPayments":False}
    passed("Actual middle-click and keyboard close remove Exchange, return to its remembered account and permit reopening without credentials or funds")

def exchange_step_target(number,rows,geometry,diagnostics=None):
    # Static words locate navigation only. OCR may omit the numbered circle or
    # render the arrow as punctuation/a digit; neither supplies its identity.
    # Direction, unique page anchors and owned geometry remain mandatory.
    labels={1:("deposit",),2:("funding","unified"),3:("swap",),4:("unified","funding"),5:("withdraw",)}
    if type(number) is not int or number not in labels:
        raise RuntimeError("Unknown Exchange navigation step")
    x,y,w,h=geometry
    if min(x,y)<0 or min(w,h)<200 or x+w>1600 or y+h>1100:
        raise RuntimeError("Exchange navigation exceeds the owned public display")
    def phrases(wanted,region):
        left,top,right,bottom=region
        lines=[]
        for index,row in enumerate(rows):
            if len(row)!=12:continue
            xx,yy,ww,hh=(int(row[i]) for i in (6,7,8,9))
            if not (ww>0 and 8<=hh<=36 and left<xx<xx+ww<right and top<yy<yy+hh<bottom):continue
            words=re.findall(r"[^\W\d_]+",row[11].casefold())
            if not words:continue
            center=yy+hh/2
            line=next((line for line in lines if abs(line[0]-center)<=6),None)
            if line is None:line=[center,[]];lines.append(line)
            line[1].append((xx,yy,ww,hh,index,words))
        found=[]
        for _,line in lines:
            tokens=[(word,box) for box in sorted(line,key=lambda value:value[0]) for word in box[5]]
            for start in range(len(tokens)-len(wanted)+1):
                match=tokens[start:start+len(wanted)]
                if tuple(word for word,_ in match)!=wanted:continue
                boxes=[]
                for _,box in match:
                    if not boxes or box[4]!=boxes[-1][4]:boxes.append(box)
                if any(not 0<=after[0]-before[0]-before[2]<=max(64,after[3]*3)
                       or abs(after[1]+after[3]/2-before[1]-before[3]/2)>6
                       for before,after in zip(boxes,boxes[1:])):continue
                found.append((boxes[0][0],min(box[1] for box in boxes),boxes[-1][0]+boxes[-1][2],max(box[1]+box[3] for box in boxes)))
        return found
    owned=(x,y,x+w,y+h-31)
    titles=phrases(("bybit","exchange"),owned)
    guidance=phrases(("connect","your","bybit","account","in","settings"),owned)
    # Navigation remains above the exact disconnected guidance on every page.
    # The complete inventory is below action controls and cannot anchor tabs.
    if len(titles)!=1 or len(guidance)!=1:
        raise RuntimeError("Exchange navigation anchors were not uniquely visible")
    title,boundary=titles[0],guidance[0]
    region=(x+12,title[3]+2,x+w-12,boundary[1]-2)
    if not 30<=region[3]-region[1]<=300:
        raise RuntimeError("Exchange navigation band was incomplete or ambiguous")
    matches=phrases(labels[number],region)
    if len(matches)!=1:
        raise RuntimeError("Exchange navigation direction was not uniquely visible")
    rect=matches[0]
    if diagnostics is not None:
        diagnostics.update(step=number,window=list(geometry),region=list(region),label=list(rect),digitRequired=False)
    return ((rect[0]+rect[2])//2,(rect[1]+rect[3])//2)

def click_exchange_step(number,heading):
    rows,_,geometry=public_rows(with_geometry=True)
    observed={}
    point=exchange_step_target(number,rows,geometry,observed)
    window,_=desktop.wait("CryptoWallet")
    if desktop.secret_window():raise PrivateWindowVisible("Private dialog appeared before Exchange navigation")
    if desktop.geometry(window)!=geometry:
        raise RuntimeError("Exchange window moved before navigation")
    desktop.focus(window);desktop.click(*point);desktop.park_pointer();time.sleep(.25)
    wait(lambda:heading in text())
    if desktop.secret_window():raise RuntimeError("Exchange navigation requested private approval")
    report.setdefault("exchangeStepNavigation",[]).append(observed)

def exchange_public_field(label):
    # Scroll only the owned public page until both the label and its input/error
    # area fit. A taller valid form is not a reason to click outside its viewport.
    for _ in range(8):
        rows,_,geometry=public_rows(with_geometry=True)
        point=public_words_position(label,rows)
        if point and point[1]+140<geometry[1]+geometry[3]-31:return point
        scroll_public(5,2)
    raise RuntimeError("Exchange field did not fit the owned public viewport: "+label)

def exchange_inventory_headers(rows,geometry):
    x,y,w,h=geometry
    if min(x,y)<0 or min(w,h)<200 or x+w>1600 or y+h>1100:
        raise RuntimeError("Exchange inventory exceeds the owned public display")
    labels=("Asset","Funding balance","Unified balance","Network","Deposit","Withdrawal")
    columns=[[box for box in public_label_boxes(label,rows)
              if x+12<box[0]<box[2]<x+w-12 and y+77<box[1]<box[3]<y+h-31]
             for label in labels]
    matches=[]
    for anchor in columns[1]:
        center=(anchor[1]+anchor[3])/2
        same_row=[[box for box in column if abs((box[1]+box[3])/2-center)<=6] for column in columns]
        if any(len(column)!=1 for column in same_row):continue
        selected=[column[0] for column in same_row]
        if any(left[2]>=right[0] for left,right in zip(selected,selected[1:])):continue
        matches.append(selected)
    if len(matches)!=1:return None
    return matches[0]

def exchange_balance_headers(rows,geometry,unified_only=False,funding_only=False):
    x,y,w,h=geometry
    if min(x,y)<0 or min(w,h)<200 or x+w>1600 or y+h>1100:
        raise RuntimeError("Exchange balances exceed the owned public display")
    owned=lambda box:x+12<box[0]<box[2]<x+w-12 and y+77<box[1]<box[3]<y+h-31
    if unified_only and funding_only:return None
    labels=("Asset","Unified balance") if unified_only else ("Asset","Funding balance") if funding_only else ("Asset","Funding balance","Unified balance")
    columns=[[box for box in public_label_boxes(label,rows) if owned(box)] for label in labels]
    forbidden=("Funding balance","Network","Deposit","Withdrawal") if unified_only else ("Unified balance","Network","Deposit","Withdrawal") if funding_only else ("Network","Deposit","Withdrawal")
    extras=[box for label in forbidden for box in public_label_boxes(label,rows) if owned(box)]
    found=[]
    for anchor in columns[1]:
        center=(anchor[1]+anchor[3])/2
        same=[[box for box in column if abs((box[1]+box[3])/2-center)<=6] for column in columns]
        if any(len(column)!=1 for column in same):continue
        chosen=[column[0] for column in same]
        if any(left[2]>=right[0] for left,right in zip(chosen,chosen[1:])):continue
        if any(abs((box[1]+box[3])/2-center)<=6 for box in extras):continue
        found.append(chosen)
    return found[0] if len(found)==1 else None

def exchange_balance_caption(rows,geometry,headers,unified_only=False,funding_only=False):
    if not headers:return None
    x,y,w,h=geometry
    owned=lambda box:x+12<box[0]<box[2]<x+w-12 and y+77<box[1]<box[3]<y+h-31
    if not all(owned(box) for box in headers):return None
    if unified_only and funding_only:return None
    title="Bybit Unified balances" if unified_only else "Bybit Funding balances" if funding_only else "Bybit Funding and Unified balances"
    captions=[box for box in public_label_boxes(title,rows) if owned(box) and abs(box[0]-headers[0][0])<=24 and 0<min(header[1] for header in headers)-box[3]<=70]
    return captions[0] if len(captions)==1 else None

def exchange_balance_refresh_above(rows,geometry,caption,headers):
    if not caption or not headers or len(headers)!=3:return None
    x,y,w,h=geometry
    owned=lambda box:x+12<box[0]<box[2]<x+w-12 and y+77<box[1]<box[3]<y+h-31
    if not owned(caption) or not all(owned(box) for box in headers):return None
    controls=[box for box in public_label_boxes("Refresh balances",rows) if owned(box)]
    if len(controls)!=1:return None
    control=controls[0]
    # A direct button stretches across the native column; its label is centered
    # while the table caption is left-aligned. Bind the label to this table's
    # owned horizontal span without inventing a left-alignment requirement.
    if not headers[0][0]<=control[0]<control[2]<=headers[-1][2] or not 0<caption[1]-control[3]<=180:return None
    return control

def exchange_deposit_inventory_evidence(rows,geometry,funding_only=False):
    x,y,w,h=geometry
    if min(x,y)<0 or min(w,h)<200 or x+w>1600 or y+h>1100:
        raise RuntimeError("Exchange diagnostic exceeds the owned public display")
    owned=lambda box:x+12<box[0]<box[2]<x+w-12 and y+77<box[1]<box[3]<y+h-31
    labels=("Refresh balances","Bybit Funding and Unified balances","Bybit Funding balances","Asset","Funding balance","Unified balance","Show zero balances","Load Bybit assets and networks","Bybit assets and networks","Network","Deposit","Withdrawal")
    tokens=("Refresh","balances","Bybit","Funding","and","Unified","Asset","balance","Show","zero","Network","Deposit","Withdrawal")
    boxes=lambda label:[list(box) for box in public_label_boxes(label,rows) if owned(box)]
    headers=exchange_balance_headers(rows,geometry,funding_only=funding_only)
    caption=exchange_balance_caption(rows,geometry,headers,funding_only=funding_only)
    refresh=exchange_balance_refresh_above(rows,geometry,caption,headers)
    return {"labels":{label:boxes(label) for label in labels},"tokens":{token:boxes(token) for token in tokens},"compactHeadersMatched":bool(headers),"captionMatched":bool(caption),"refreshAboveMatched":bool(refresh),"networkHeadersMatched":bool(exchange_inventory_headers(rows,geometry))}

def exchange_public_frame_contrast_rows(picture):
    # Decode the same immutable public frame already admitted by public_rows.
    # No pixels, arbitrary text or temporary image file leave this process.
    converted=ImageOps.grayscale(picture).point(lambda value:0 if value<210 else 255)
    data=io.BytesIO()
    converted.resize((picture.width*2,picture.height*2),Image.Resampling.LANCZOS).save(data,format="PNG")
    raw=subprocess.check_output(["tesseract","stdin","stdout","--psm","11","tsv"],input=data.getvalue(),stderr=subprocess.DEVNULL)
    rows=[]
    for line in raw.decode().splitlines()[1:]:
        fields=line.split("\t")
        if len(fields)==12 and fields[11].strip():
            for position in (6,7,8,9):fields[position]=str(int(fields[position])//2)
            rows.append(fields)
    return rows

def exchange_selection_instructions_absent(rows,geometry):
    x,y,w,h=geometry
    if min(x,y)<0 or min(w,h)<200 or x+w>1600 or y+h>1100:
        raise RuntimeError("Exchange instructions exceed the owned public display")
    owned=lambda box:x+12<box[0]<box[2]<x+w-12 and y+77<box[1]<box[3]<y+h-31
    for instruction in ("Select an asset with a positive Funding balance", "Select an asset in the balances table", "Select an asset with a positive Unified balance"):
        if any(owned(box) for box in public_label_boxes(instruction,rows)):
            raise RuntimeError("Removed Exchange asset-selection instruction remains visible")

def exchange_unselected_withdrawal(rows,geometry):
    x,y,w,h=geometry
    if exchange_disconnected_context(rows,geometry) is None:raise RuntimeError("Disconnected withdrawal context is missing")
    owned=lambda box:x+12<box[0]<box[2]<x+w-12 and y+201<box[1]<box[3]<y+h-31
    if any(owned(box) for box in public_label_boxes("Asset to withdraw",rows)):raise RuntimeError("Removed withdrawal asset dropdown remains visible")
    if any(owned(box) for box in public_label_boxes("Selected asset",rows)):raise RuntimeError("Disconnected balances fabricated a selected withdrawal asset")
    exchange_selection_instructions_absent(rows,geometry)
    return {"selectionInstructions":False,"assetDropdown":False,"authenticatedWithdrawalRowSelection":"NOT_RUN","selectedOrWithdrawn":False}

def exchange_disconnected_context(rows,geometry):
    x,y,w,h=geometry
    if min(x,y)<0 or min(w,h)<200 or x+w>1600 or y+h>1100:
        raise RuntimeError("Exchange context exceeds the owned public display")
    owned=lambda box:x+12<box[0]<box[2]<x+w-12 and y+77<box[1]<box[3]<y+h-31
    titles=[box for box in public_label_boxes("Bybit Exchange",rows) if owned(box)]
    guidance=[box for box in public_label_boxes("Connect your Bybit account in Settings",rows) if owned(box)]
    if len(titles)!=1 or len(guidance)!=1 or not 0<guidance[0][1]-titles[0][3]<=300:return None
    return guidance[0]

def retain_exchange_control_failure(geometry,target,kind):
    # Only the already measured public observation region is diagnostic. Never
    # publish a prompt, credentials, a whole desktop or unowned window pixels.
    if kind not in ("move-control","deposit-control"):raise RuntimeError("Unexpected public Exchange diagnostic kind")
    rows,picture,current=public_rows(with_picture=True,with_geometry=True)
    if current!=geometry:raise RuntimeError("Exchange diagnostic window changed")
    x,y,w,h=geometry
    crop=(x+12,max(y+201,target[1]-70),x+w-12,min(y+h-31,target[3]+330))
    if not(x<crop[0]<crop[2]<x+w and y<crop[1]<crop[3]<y+h):raise RuntimeError("Exchange diagnostic crop exceeds owned bounds")
    window=verify_public_tab_frame(geometry)
    desktop.assert_dialog_owner(window)
    path=REPORTS/(args.report_name+"-public-"+kind+"-failure.png")
    with tempfile.NamedTemporaryFile(dir=REPORTS,prefix="owned-public-control-",suffix=".png",delete=False) as output:
        temporary=pathlib.Path(output.name)
    try:
        picture.crop(crop).save(temporary,format="PNG")
        if verify_public_tab_frame(geometry)!=window:raise RuntimeError("Exchange diagnostic owner changed")
        desktop.assert_dialog_owner(window)
        temporary.replace(path)
        report["exchangeMoveFailure"]={"artifact":path.name,"publicCrop":list(crop),"target":list(target)}
    finally:
        temporary.unlink(missing_ok=True)

def blur_exchange_deposit_amount():
    # The heading is public and noninteractive. Recheck its captured owner
    # before using it to retire the keyboard focus ring around the amount.
    rows,_,geometry=public_rows(with_geometry=True)
    x,y,w,h=geometry
    labels=[box for box in public_label_boxes("Deposit to Funding",rows) if x+12<box[0]<box[2]<x+w-12 and y+201<box[1]<box[3]<y+h-31]
    if len(labels)!=1:raise RuntimeError("Deposit heading was not uniquely visible before amount geometry")
    if desktop.secret_window():raise PrivateWindowVisible("Private dialog appeared before deposit amount observation")
    window,_=desktop.wait("CryptoWallet")
    if desktop.geometry(window)!=geometry:raise RuntimeError("Exchange window moved before deposit amount observation")
    desktop.assert_dialog_owner(window)
    box=labels[0];desktop.focus(window);desktop.click((box[0]+box[2])//2,(box[1]+box[3])//2);desktop.park_pointer();time.sleep(.2)

def exchange_transfer_geometry(number,rows,picture,geometry):
    if number not in (1,2,4):raise RuntimeError("Unknown Exchange transfer direction")
    x,y,w,h=geometry
    if picture.mode!="RGB" or min(x,y)<0 or min(w,h)<200 or x+w>picture.width or y+h>picture.height:raise RuntimeError("Exchange transfer exceeds owned public display")
    owned=lambda box:x+12<box[0]<box[2]<x+w-12 and y+201<box[1]<box[3]<y+h-31
    amounts=[box for box in public_label_boxes("Deposit amount" if number==1 else "Amount to move",rows) if owned(box)]
    if len(amounts)!=1:raise RuntimeError("Transfer amount and action were not uniquely visible")
    label=amounts[0]
    action_text="Deposit" if number==1 else "Move to Unified" if number==2 else "Move to Funding"
    if number==1 and any(owned(box) for box in public_label_boxes("Deposit max",rows)):raise RuntimeError("Removed Deposit Max button remains visible")
    actions=[box for box in public_label_boxes(action_text,rows) if owned(box) and label[3]+6<box[1]<label[3]+51]
    if len(actions)!=1:raise RuntimeError("Transfer amount and action were not uniquely visible")
    action=actions[0]
    cy=(action[1]+action[3])//2
    if not 10<=action[1]-label[3]<=50 or action[0]<=label[2]+100:raise RuntimeError("Transfer action is not beside the amount input")
    colors=palette()
    borders=(colors["border"],colors["primary"],colors["error"],tuple(round(.45*a+.55*b) for a,b in zip(colors["border"],colors["surface"])))
    outlined=lambda xx,yy:any(max(abs(a-b) for a,b in zip(picture.getpixel((xx,yy)),wanted))<=3 for wanted in borders)
    edges=[]
    for xx in range(max(x+13,label[0]-5),min(x+w-13,action[2]+35)):
        if all(outlined(xx,cy+dy) for dy in (-5,0,5)):
            if not edges or xx>edges[-1][-1]+1:edges.append([])
            edges[-1].append(xx)
    lines=[span[0] for span in edges if len(span)<=3]
    left=[xx for xx in lines if abs(xx-label[0])<=4]
    middle=[xx for xx in lines if label[2]+10<xx<action[0]-5]
    right=[xx for xx in lines if action[2]+5<xx<action[2]+35]
    if "report" in globals():report.setdefault("exchangeAmountMeasurements",[]).append({"step":number,"amountLabel":list(label),"actionLabel":list(action),"edges":lines,"left":left,"middle":middle,"right":right})
    if len(left)!=1 or len(middle)!=2 or len(right)!=1 or not 5<=middle[1]-middle[0]<=20:raise RuntimeError("Transfer input and action outlines are not independent")
    if not 150<=middle[0]-left[0]<=min(600,w*.65):raise RuntimeError("Transfer amount input is not compact")
    def rectangle(l,r):
        full=lambda yy:all(outlined(xx,yy) for xx in (l+8,(l+r)//2,r-8))
        tops=[yy for yy in range(max(y+201,action[1]-26),action[1]-1) if full(yy)]
        bottoms=[yy for yy in range(action[3]+1,min(y+h-31,action[3]+27)) if full(yy)]
        if len(tops)!=1 or len(bottoms)!=1 or not 34<=bottoms[0]-tops[0]<=65:raise RuntimeError("Transfer control outline is incomplete")
        return [l,tops[0],r,bottoms[0]]
    field,button=rectangle(left[0],middle[0]),rectangle(middle[1],right[0])
    if abs(field[3]-button[3])>2 or abs((field[3]-field[1])-(button[3]-button[1]))>4:raise RuntimeError("Transfer amount and action are not aligned")
    if any(max(abs(a-b) for a,b in zip(picture.getpixel(point),colors["disabled"]))>3 for point in ((button[0]+6,button[1]+6),(button[2]-6,button[1]+6),(button[0]+6,button[3]-6),(button[2]-6,button[3]-6))):raise RuntimeError("Unselected transfer action was not visibly disabled")
    return {"input":field,"button":button,"sameRow":True,"compactAmount":True}

def click_unverified_exchange_move(number):
    exchange_public_field("Amount to move")
    rows,picture,geometry=public_rows(contrast=True,with_picture=True,with_geometry=True)
    try:measured=exchange_transfer_geometry(number,rows,picture,geometry)
    except RuntimeError:
        amount=public_label_boxes("Amount to move",rows)
        if len(amount)==1:retain_exchange_control_failure(geometry,amount[0],"move-control")
        raise
    if desktop.secret_window():raise PrivateWindowVisible("Private dialog appeared before unverified transfer action")
    window,_=desktop.wait("CryptoWallet")
    if desktop.geometry(window)!=geometry:raise RuntimeError("Exchange window moved before unverified transfer action")
    desktop.assert_dialog_owner(window)
    box=measured["button"]
    desktop.focus(window);desktop.click((box[0]+box[2])//2,(box[1]+box[3])//2);desktop.park_pointer();time.sleep(.4)
    if desktop.secret_window():raise RuntimeError("Unverified transfer action opened authority or an error dialog")
    report.setdefault("exchangeUnverifiedMoveTargets",[]).append({"step":number,**measured,"contrastPass":True,"privatePrompt":False})

def exchange_zero_filter_state(rows,picture,geometry):
    x,y,w,h=geometry
    if picture.mode!="RGB" or min(x,y)<0 or min(w,h)<200 or x+w>picture.width or y+h>picture.height:raise RuntimeError("Exchange filter exceeds owned public display")
    labels=[box for box in public_label_boxes("Show zero balances",rows) if x+35<box[0]<box[2]<x+w-12 and y+201<box[1]<box[3]<y+h-31]
    if len(labels)!=1:raise RuntimeError("Show zero balances was not uniquely visible")
    label=labels[0];cx,cy=label[0],(label[1]+label[3])//2
    region=(max(x+12,cx-40),max(y+201,cy-13),cx-5,min(y+h-31,cy+14))
    background=palette()["surface"]
    points={(xx,yy) for xx in range(region[0],region[2]) for yy in range(region[1],region[3]) if max(abs(a-b) for a,b in zip(picture.getpixel((xx,yy)),background))>30}
    components=[]
    while points:
        todo=[points.pop()];group=[]
        while todo:
            point=todo.pop();group.append(point)
            for dx,dy in ((-1,0),(1,0),(0,-1),(0,1),(-1,-1),(1,1),(-1,1),(1,-1)):
                neighbor=(point[0]+dx,point[1]+dy)
                if neighbor in points:points.remove(neighbor);todo.append(neighbor)
        l,r=min(p[0] for p in group),max(p[0] for p in group)+1
        t,b=min(p[1] for p in group),max(p[1] for p in group)+1
        if 13<=r-l<=20 and 13<=b-t<=20 and abs((t+b)//2-cy)<=3:components.append((l,t,r,b))
    if len(components)!=1:raise RuntimeError("Zero-balance checkbox was not uniquely measured")
    box=components[0];l,t,r,b=box
    accent=palette()["primary"]
    marked=sum(max(abs(a-b) for a,b in zip(picture.getpixel((xx,yy)),accent))<=12 for xx in range(l+3,r-3) for yy in range(t+3,b-3))
    return {"box":list(box),"checked":marked>=8}

def observe_exchange_zero_filter_toggle():
    rows,picture,geometry=public_rows(with_picture=True,with_geometry=True)
    before=exchange_zero_filter_state(rows,picture,geometry)
    if before["checked"]:raise RuntimeError("Zero-balance assets were visible by default")
    def toggle():
        if desktop.secret_window():raise PrivateWindowVisible("Private dialog appeared before zero-balance filter")
        window,_=desktop.wait("CryptoWallet")
        if desktop.geometry(window)!=geometry:raise RuntimeError("Exchange window moved before zero-balance filter")
        desktop.assert_dialog_owner(window)
        box=before["box"];desktop.focus(window);desktop.click((box[0]+box[2])//2,(box[1]+box[3])//2);desktop.park_pointer();time.sleep(.3)
    for checked in (True,False):
        toggle()
        rows,frame,bounds=public_rows(with_picture=True,with_geometry=True)
        if bounds!=geometry:raise RuntimeError("Exchange window moved during zero-balance filter")
        state=exchange_zero_filter_state(rows,frame,bounds)
        if state["box"]!=before["box"] or state["checked"]!=checked:raise RuntimeError("Zero-balance checkbox did not retain its explicit user state")
        if desktop.secret_window():raise PrivateWindowVisible("Zero-balance filter requested authority")
    report["exchangeZeroBalanceFilter"]={"defaultChecked":False,"toggleOnAndOff":True,"checkbox":before["box"],"authenticatedRowsObserved":False,"preparedOrSent":False}

def observe_exchange_inventory(number):
    # Establish the exact owned disconnected page before scrolling its public
    # tables. Scroll is the only action between context and table observations.
    scroll_public(4,35)
    rows,_,context_geometry=public_rows(with_geometry=True)
    context=exchange_disconnected_context(rows,context_geometry)
    if context is None:raise RuntimeError("Disconnected Exchange context missing before inventory observation")
    balances=caption=load_control=zero_filter=refresh_above=None
    for attempt in range(8):
        rows,picture,geometry=public_rows(with_picture=True,with_geometry=True)
        if geometry!=context_geometry:raise RuntimeError("Exchange window moved during inventory observation")
        if exchange_inventory_headers(rows,geometry):raise RuntimeError("Network catalogue loaded before an explicit request")
        exchange_selection_instructions_absent(rows,geometry)
        if number in (1,5):
            frame={"frame":attempt+1,"window":list(geometry),"ordinary":exchange_deposit_inventory_evidence(rows,geometry,funding_only=number==5)}
            if appearance["theme"]=="light":
                # Disabled Refresh and catalogue Load text need the existing
                # Light-theme contrast treatment on Deposit and Withdraw.
                # All predicates below use this one immutable owned frame.
                rows=exchange_public_frame_contrast_rows(picture)
                frame["contrast"]=exchange_deposit_inventory_evidence(rows,geometry,funding_only=number==5)
            report.setdefault("exchangeDepositInventoryFrames" if number==1 else "exchangeWithdrawalInventoryFrames",[]).append(frame)
            exchange_selection_instructions_absent(rows,geometry)
        if public_label_boxes("Show zero balances",rows):
            zero_filter=exchange_zero_filter_state(rows,picture,geometry)
            if zero_filter["checked"]:raise RuntimeError("Zero-balance assets were visible by default")
        candidate=exchange_balance_headers(rows,geometry,unified_only=number==3,funding_only=number==5)
        measured_caption=exchange_balance_caption(rows,geometry,candidate,unified_only=number==3,funding_only=number==5)
        if measured_caption:
            if number==1:
                measured_refresh=exchange_balance_refresh_above(rows,geometry,measured_caption,candidate)
                if measured_refresh:balances,caption,refresh_above=candidate,measured_caption,measured_refresh
            else:balances,caption=candidate,measured_caption
        if exchange_inventory_headers(rows,geometry):raise RuntimeError("Network catalogue loaded before an explicit request")
        if number in (1,5):
            x,y,w,h=geometry
            controls=[box for box in public_label_boxes("Load Bybit assets and networks",rows) if x+12<box[0]<box[2]<x+w-12 and y+77<box[1]<box[3]<y+h-31]
            if len(controls)==1:load_control=controls[0]
        if balances and caption and zero_filter is not None and (load_control or number not in (1,5)):
            if desktop.secret_window():raise PrivateWindowVisible("Private dialog appeared during Exchange inventory observation")
            if desktop.geometry(desktop.wait("CryptoWallet")[0])!=geometry:
                raise RuntimeError("Exchange window moved during inventory observation")
            report.setdefault("exchangeInventoryObservations",[]).append({"step":number,"window":list(geometry),"balanceHeaders":[list(box) for box in balances],"balanceCaption":list(caption),"unifiedOnly":number==3,"fundingOnly":number==5,"networkHeaders":[],"networkLoadControl":list(load_control) if load_control else [],"networkCatalogueLoadedByDefault":False,"disconnectedGuidance":list(context),"disconnectedStateObservedBeforeScroll":True,"authenticatedRowsObserved":False,"zeroBalanceFilter":zero_filter,"refreshAboveBalances":list(refresh_above) if refresh_above else [],"contrastPass":number in (1,5) and appearance["theme"]=="light","selectionInstructions":False,"authenticatedRefreshPreservesKnownRows":"NOT_RUN","authenticatedRefreshFailureStatus":"NOT_RUN"})
            return
        scroll_public(5,2)
    raise RuntimeError("Exchange compact balances and expected catalogue Load control did not fit the owned viewport")

def exchange_return_visibility(kind,rows,geometry):
    x,y,w,h=geometry
    if min(x,y)<0 or min(w,h)<200 or x+w>1600 or y+h>1100:
        raise RuntimeError("Exchange return exceeds the owned public display")
    def owned(box):return x+12<box[0]<box[2]<x+w-12 and y+201<box[1]<box[3]<y+h-31
    if kind=="root":
        add=[box for box in public_label_boxes("Add deterministic account",rows) if owned(box)]
        recover=[box for box in public_label_boxes("Recover deterministic accounts",rows) if owned(box)]
        # Recover has a heading and a separate action. Both must be visible;
        # an isolated heading does not establish the usable root controls.
        if len(add)!=1 or len(recover)!=2:return None
        return {"add":list(add[0]),"recover":list(max(recover,key=lambda box:box[1]))}
    if kind!="overview":raise RuntimeError("Unknown Exchange return destination")
    columns=[boxes for boxes in account_overview_headers(rows) if all(owned(box) for box in boxes)]
    if len(columns)!=1:return None
    columns=columns[0]
    left,right=columns[0][0]-8,columns[1][0]-8
    expected={"ethereum","near","hyperevm","hypercore","aptos","base","arbitrum","ton","bitcoin"}
    networks=[row for row in rows if row[11].lower() in expected
              and left<=int(row[6])<int(row[6])+int(row[8])<=right
              and columns[0][3]<int(row[7])<int(row[7])+int(row[9])<y+h-45]
    if len(networks)!=9 or {row[11].lower() for row in networks}!=expected:return None
    return {"headers":[list(box) for box in columns],"visibleNetworks":9}

def observe_exchange_return(kind):
    def ready():
        rows,_,geometry=public_rows(with_geometry=True)
        observed=exchange_return_visibility(kind,rows,geometry)
        if observed is None:return None
        if desktop.secret_window():raise PrivateWindowVisible("Private dialog appeared during Exchange return observation")
        if desktop.geometry(desktop.wait("CryptoWallet")[0])!=geometry:
            raise RuntimeError("Wallet window moved during Exchange return observation")
        return observed
    return wait(ready)

def exchange_scroll_return_campaign():
    observations=[]
    for attempt in range(3):
        stage("Scroll Exchange inventory before wallet return "+str(attempt+1))
        click("Exchange",top=True)
        # Reopening an already active Exchange page correctly preserves its
        # scroll. Prepare its header before seeking inventory; root/account
        # returns below must recover their own position without this helper.
        scroll_public(4,35)
        wait(lambda:"Bybit Exchange" in text())
        observe_exchange_inventory(3)
        scroll_public(5,8)
        rows=public_rows()
        if public_label_boxes("Bybit Exchange",rows):
            raise RuntimeError("Exchange page was not vertically displaced before return regression")
        stage("Return to Main wallet without scrolling "+str(attempt+1))
        click("Main wallet",top=True)
        root=observe_exchange_return("root")
        stage("Return to Account 0 without scrolling "+str(attempt+1))
        click("Account 0",top=True)
        overview=observe_exchange_return("overview")
        observations.append({"attempt":attempt+1,"rootControls":root,"overview":overview,"manualScrollAfterNavigation":False,"credentialsOrPayments":False})
    report["exchangeScrollReturns"]=observations
    passed("Three scrolled Exchange roundtrips show Main wallet controls and all nine Account 0 networks immediately without corrective scrolling")

def exchange_wizard_draft_campaign():
    stage("Locate the disconnected Bybit Exchange heading and guidance")
    click("Exchange",top=True);scroll_public(4,35)
    wait(lambda:"Bybit Exchange" in text() and "Connect your Bybit account in Settings" in text())
    stage("Locate the disconnected Deposit action and source selectors")
    wait(lambda:"Deposit to Funding" in text() and "Asset to deposit" in text())
    choose_public_option("Network / source account",0)
    choose_public_option("Asset to deposit",0)
    if "Refresh market / deposit address" in text():
        raise RuntimeError("Removed deposit-address refresh button remains visible")
    stage("Verify removed Exchange status gear controls")
    rows,picture,geometry=public_rows(with_picture=True,with_geometry=True)
    context=exchange_disconnected_context(rows,geometry)
    source=public_label_boxes("Network / source account",rows)
    if context is None or len(source)!=1:raise RuntimeError("Deposit context missing before status-control check")
    region=(geometry[0]+12,context[3]+2,geometry[0]+geometry[2]-12,source[0][1]-2)
    if public_icon_rectangles(picture,region) or public_icon_rectangles(picture,region,disabled=True):raise RuntimeError("Removed Exchange status gear controls remain visible")
    report["exchangeStatusControls"]={"observationButtons":0,"privatePrompt":False}
    def fill_deposit(value):
        stage("Validate the visible disconnected deposit amount")
        point=exchange_public_field("Deposit amount")
        desktop.click(point[0],point[1]+40);desktop.key("a",ctrl=True)
        desktop.type(value);desktop.park_pointer();time.sleep(.25)
    for value in ("-1","1e3","0","NaN"):
        fill_deposit(value)
        wait(lambda:"Enter a positive ETH amount" in text())
        if desktop.secret_window():raise RuntimeError("Invalid wizard draft requested credentials or authority")
    fill_deposit("1")
    wait(lambda:"Enter a positive ETH amount" not in text())
    if "Bybit deposit address:" in text():raise RuntimeError("Disconnected wizard invented an exchange deposit address")
    stage("Measure the compact Deposit amount and neighboring action")
    # Typing leaves a keyboard focus ring outside the input. Blur through the
    # actual public heading before measuring its own input/button borders.
    blur_exchange_deposit_amount()
    rows,picture,geometry=public_rows(contrast=True,with_picture=True,with_geometry=True)
    try:report["exchangeDepositAmountRow"]=exchange_transfer_geometry(1,rows,picture,geometry)
    except RuntimeError:
        amount=public_label_boxes("Deposit amount",rows)
        if len(amount)==1:retain_exchange_control_failure(geometry,amount[0],"deposit-control")
        raise
    navigation=[]
    inventory_pages=[]
    withdrawal_selection=None
    unverified_transfers=[]
    for number,heading in ((3,"Swap on Spot"),(2,"Move Funding to Unified"),(4,"Move Unified to Funding"),(5,"Withdraw to wallet"),(1,"Deposit to Funding")):
        stage("Inspect balance table and controls in Exchange step "+str(number))
        scroll_public(4,35)
        click_exchange_step(number,heading)
        if desktop.secret_window():raise RuntimeError("Exchange step navigation requested private approval")
        visible=text()
        if "Refresh Bybit status" in visible or number in (2,4) and "Refresh Funding / Unified balances" in visible:
            raise RuntimeError("Removed duplicate wizard refresh control remains visible")
        if number in (2,4):
            rows,_,geometry=public_rows(with_geometry=True)
            exchange_selection_instructions_absent(rows,geometry)
            if "Asset to move" in text():raise RuntimeError("Removed transfer asset dropdown remains visible")
            click_unverified_exchange_move(number)
            if "Selected asset:" in text():raise RuntimeError("Disconnected balances fabricated a selected asset")
            unverified_transfers.append(number)
        if number==5:
            rows,_,geometry=public_rows(with_geometry=True)
            withdrawal_selection=exchange_unselected_withdrawal(rows,geometry)
            if desktop.secret_window():raise PrivateWindowVisible("Private dialog appeared during withdrawal table observation")
            window,_=desktop.wait("CryptoWallet")
            if desktop.geometry(window)!=geometry:raise RuntimeError("Withdrawal window moved during table observation")
            desktop.assert_dialog_owner(window)
            exchange_public_field("Total withdrawal debit")
            exchange_public_field("Recent withdrawals")
            wait(lambda:"Withdrawal requests have not been loaded yet" in text())
            report["exchangeWithdrawalHistoryUI"]={"recentRequestsSection":True,"disconnectedStateExplicit":True,"providerRecordsOrBalancesFabricated":False,"liveWhitelistAndRequestStatus":"NOT_RUN"}
            scroll_public(4,35)
        stage("Inspect the disconnected balance table in Exchange step "+str(number))
        observe_exchange_inventory(number)
        if number==3:
            observe_exchange_zero_filter_toggle()
            scroll_to_public_words("Recent swaps")
            scroll_to_public_words("Connect Bybit to load recent swaps")
            if desktop.secret_window():raise PrivateWindowVisible("Private dialog appeared during swap history observation")
            report["exchangeSwapHistoryUI"]={"recentSwapsSection":True,"disconnectedStateExplicit":True,"providerRecordsOrBalancesFabricated":False,"authenticatedRecentSwaps":"NOT_RUN"}
        inventory_pages.append(number)
        scroll_public(4,35)
        navigation.append(number)
    if "Connect your Bybit account in Settings" not in text():raise RuntimeError("Disconnected navigation invented an authenticated exchange session")
    report["exchangeWizardDraft"]={"sequentialSteps":5,"initialStep":"Deposit to Funding","freelySelectableSteps":True,"navigationSequence":navigation,"networkAndAssetSelectors":True,"compactBalanceSteps":inventory_pages,"unifiedOnlyBalanceSteps":[3],"fundingOnlyBalanceSteps":[5],"networkCatalogueSteps":[],"networkCatalogueLoadSteps":[1,5],"networkCatalogueLoadedByDefault":False,"authenticatedInventoryRows":"NOT_RUN","authenticatedPositiveTransferChoices":"NOT_RUN","unverifiedMoveActionsInert":unverified_transfers,"withdrawalTableSelection":withdrawal_selection,"authenticatedWithdrawalRowsIncludingSLP":"NOT_RUN","removedManualRefreshControls":True,"observationGearButtons":False,"depositMaxButton":False,"zeroBalanceFilterDefaultOff":True,"transferSelectionFromTable":True,"malformedAmountsRejected":["-1","1e3","0","NaN"],"credentialsOrPayments":False,"liveAddressRead":"NOT_RUN"}
    passed("Actual disconnected Exchange steps navigate freely, validate deposit drafts and create no address, approval or payment")

def exchange_input_campaign():
    exchange_wizard_draft_campaign()
    click_exchange_step(3,"Swap on Spot")
    market=exchange_public_field("Spot market")
    desktop.click(market[0]+35,market[1]+40);desktop.key("a",ctrl=True);desktop.type("BTC");desktop.park_pointer()
    wait(lambda:"No markets match your search" in text())
    if desktop.secret_window():raise RuntimeError("Searching an unverified spot catalogue requested authority")
    desktop.key("Escape");desktop.park_pointer()
    wait(lambda:"No markets match your search" not in text())
    report["exchangeSpotSearch"]={"publicQuery":"BTC","emptyUnverifiedCatalogueExplicit":True,"marketSelectedOrInvented":False}
    for side,index in (("Buy",0),("Sell",1)):
        stage("Verify disconnected "+side+" prices and available funds")
        scroll_public(4,35)
        exchange_public_field("Buy / Sell")
        choose_public_option("Buy / Sell",index)
        # Mode tabs add legitimate vertical content. Seek the lower quote
        # observation before requiring its two unchanged unknown-state labels.
        scroll_to_public_words("Unified available")
        def unknown_quote_visible():
            visible=text()
            return "Last price: not yet verified" in visible and "Unified available: not yet verified" in visible
        wait(unknown_quote_visible)
        if desktop.secret_window():raise RuntimeError("Unpriced Buy/Sell selection requested authority")
    report["exchangeSpotDirections"]={"choices":["Buy","Sell"],"lastPriceUnknown":True,"unifiedFundsUnknown":True,"authenticatedListingsOrQuote":"NOT_RUN"}
    exchange_public_field("Amount to spend")
    if "Manage existing Bybit funds" in text():raise RuntimeError("Removed legacy Bybit controls remain reachable")
    def fill(label,value):
        point=exchange_public_field(label)
        desktop.click(point[0],point[1]+40);desktop.key("a",ctrl=True)
        if value:desktop.type(value)
        else:desktop.key("BackSpace")
        desktop.park_pointer();time.sleep(.25)
    for value in ("-1","1e3","0","NaN"):
        fill("Amount to spend",value)
        wait(lambda:"Enter a positive decimal amount" in text())
        if desktop.secret_window() or "Prepared payment" in text():raise RuntimeError("Invalid Exchange amount requested authority")
    fill("Amount to spend","1")
    wait(lambda:"positive decimal amount" not in text())
    fill("Maximum slippage","2")
    wait(lambda:"Enter a slippage limit from 0.01% to 1%" in text())
    fill("Maximum slippage","0.50")
    wait(lambda:"Enter a slippage limit" not in text())
    if desktop.secret_window():raise RuntimeError("Disconnected Exchange validation opened a credential or payment dialog")
    report["exchangeDraftValidation"]={"provider":"Bybit","disconnected":True,"malformedAmountsRejected":["-1","1e3","0","NaN"],"slippageBoundsVisible":True,"positiveDraftClearsSyntaxError":True,"preparedOrSent":False}
    passed("Disconnected Exchange rejects malformed/zero spend drafts and out-of-range slippage inline, without an API credential or payment dialog")
    exchange_scroll_return_campaign()
    exchange_automatic_swap_campaign()

def automatic_swap_unexpected_result(rows,geometry):
    # Public OCR can establish an unexpected received-amount label or standalone
    # Execute label. A prose mention of Execute is not an action observation.
    # Exact disconnected button absence is separately checked by native tests.
    x,y,w,h=geometry
    if min(x,y)<0 or min(w,h)<200 or x+w>1600 or y+h>1100:
        raise RuntimeError("Automatic Swap observation exceeds the owned public display")
    owned=[row for row in rows if len(row)==12 and x+12<int(row[6])<int(row[6])+int(row[8])<x+w-12 and y+77<int(row[7])<int(row[7])+int(row[9])<y+h-31]
    if public_label_boxes("Estimated received",owned):return True
    lines={}
    for row in owned:
        lines.setdefault(tuple(row[1:5]),[]).append(row[11].strip("·.,:!?").casefold())
    return any(words==["execute"] for words in lines.values())

def exchange_automatic_swap_campaign():
    stage("Inspect the disconnected Automatic Swap subpage")
    click("Exchange",top=True);scroll_public(4,35)
    click("Automatic Swap")
    def source_fields_visible():
        visible=text()
        return all(label in visible for label in ("Source wallet / network","Asset to send"))
    wait(source_fields_visible)
    choose_public_option("Source wallet / network",0)
    choose_public_option("Asset to send",0)
    market=exchange_public_field("Spot market")
    desktop.click(market[0]+35,market[1]+40);desktop.key("a",ctrl=True);desktop.type("BTC");desktop.park_pointer()
    wait(lambda:"No markets match your search" in text())
    if desktop.secret_window():raise PrivateWindowVisible("Searching Automatic Swap markets requested authority")
    desktop.key("Escape");desktop.park_pointer()
    wait(lambda:"No markets match your search" not in text())
    for side,index in (("Buy",0),("Sell",1)):
        exchange_public_field("Buy / Sell")
        choose_public_option("Buy / Sell",index)
        if desktop.secret_window():raise PrivateWindowVisible("Selecting Automatic Swap direction requested authority")
    exchange_public_field("Withdrawal network")
    exchange_public_field("Withdrawal wallet")
    rows,_,geometry=public_rows(with_geometry=True)
    x,y,w,h=geometry
    destination_controls={label:[box for box in public_label_boxes(label,rows) if x+12<box[0]<box[2]<x+w-12 and y+77<box[1]<box[3]<y+h-31] for label in ("Withdrawal network","Withdrawal wallet")}
    if not all(destination_controls.values()):raise RuntimeError("Automatic Swap did not display withdrawal network and wallet controls")
    for invalid in ("NaN","0.0000000000000000001"):
        point=exchange_public_field("Amount to send")
        desktop.click(point[0],point[1]+40);desktop.key("a",ctrl=True);desktop.type(invalid);desktop.park_pointer()
        wait(lambda:"Enter a positive amount within the selected asset's decimal precision" in text())
    point=exchange_public_field("Amount to send")
    desktop.click(point[0],point[1]+40);desktop.key("a",ctrl=True);desktop.type("0.1");desktop.park_pointer()
    wait(lambda:"selected asset's decimal precision" not in text())
    scroll_to_public_words("Estimate swap",contrast=True)
    rows,_,bounds=public_rows(contrast=True,with_geometry=True)
    if bounds!=geometry:raise RuntimeError("Automatic Swap window moved before its disconnected action check")
    estimate=[box for box in public_label_boxes("Estimate swap",rows) if x+12<box[0]<box[2]<x+w-12 and y+77<box[1]<box[3]<y+h-31]
    if len(estimate)!=1:raise RuntimeError("Automatic Swap Estimate control was not uniquely visible")
    if desktop.secret_window():raise PrivateWindowVisible("Automatic Swap navigation or invalid drafts requested authority")
    window,_=desktop.wait("CryptoWallet");desktop.assert_dialog_owner(window)
    box=estimate[0];desktop.click((box[0]+box[2])//2,(box[1]+box[3])//2);desktop.park_pointer();time.sleep(.3)
    if desktop.secret_window():raise PrivateWindowVisible("Disconnected Automatic Swap Estimate requested authority")
    rows,_,bounds=public_rows(with_geometry=True)
    if bounds!=geometry:raise RuntimeError("Automatic Swap window moved after its disconnected action check")
    if automatic_swap_unexpected_result(rows,bounds):raise RuntimeError("Disconnected Automatic Swap invented an executable estimate")
    scroll_public(4,35);click("Step-by-Step")
    def manual_swap_visible():
        visible=text()
        return "Bybit Exchange" in visible and "Swap on Spot" in visible
    wait(manual_swap_visible)
    rows,_,bounds=public_rows(with_geometry=True)
    for step in (1,2,3,4,5):exchange_step_target(step,rows,bounds)
    report["automaticSwapDisconnectedUI"]={"sourceNetworkAndAssetSelectors":True,"searchableSpotMarket":True,"emptyUnverifiedCatalogueExplicit":True,"localMarketSearch":"BTC","directionChoices":["Buy","Sell"],"withdrawalNetworkAndWalletControls":{label:[list(box) for box in boxes] for label,boxes in destination_controls.items()},"destinationOrEligibilityFabricated":False,"amountPrecisionRejected":True,"disconnectedEstimateInert":True,"estimateOrProviderBalanceFabricated":False,"manualFiveStepsRestored":True,"liveExecution":"NOT_RUN"}
    passed("Automatic Swap searches Spot markets and selects Buy/Sell, offers withdrawal network/wallet controls, rejects invalid precision, keeps disconnected Estimate inert and restores five manual steps")

def intents_header_target(rows,bounds):
    x,y,w,h=bounds
    if min(x,y)<0 or w<300 or h<200:raise RuntimeError("Near intents header exceeds owned bounds")
    boxes=lambda label:[box for box in address_phrase_bounds(label,rows) if x<box[0]<box[2]<x+w and y<box[1]<box[3]<y+77]
    intents,imports=boxes("Near intents"),boxes("Import")
    if len(intents)!=1 or len(imports)!=1 or not imports[0][2]<intents[0][0] or abs((imports[0][1]+imports[0][3])//2-(intents[0][1]+intents[0][3])//2)>8:
        raise RuntimeError("Near intents and Import were not one ordered pair in the public header")
    box=intents[0]
    return (box[0]+box[2])//2,(box[1]+box[3])//2

def intents_header_ocr_rows(picture,bounds,contrast=False):
    x,y,w,h=bounds
    if picture.mode!="RGB" or min(x,y)<0 or w<300 or h<200 or x+w>picture.width or y+h>picture.height:
        raise RuntimeError("Near intents header crop exceeds owned public capture")
    left,top,right,bottom=x+12,y+6,x+w-12,y+71
    crop=picture.crop((left,top,right,bottom)).convert("L")
    if appearance["theme"]=="dark":crop=ImageOps.invert(crop)
    if contrast:crop=ImageOps.autocontrast(crop).point(lambda value:0 if value<160 else 255)
    data=io.BytesIO()
    ImageOps.expand(crop.resize((crop.width*4,crop.height*4),Image.Resampling.LANCZOS),border=12,fill=255).save(data,format="PNG")
    raw=subprocess.check_output(["tesseract","stdin","stdout","--psm","11" if contrast else "6","tsv"],input=data.getvalue(),stderr=subprocess.DEVNULL,timeout=20)
    rows=[]
    for line in raw.decode().splitlines()[1:]:
        fields=line.split("\t")
        if len(fields)!=12 or not fields[11].strip():continue
        xx,yy,width,height=(int(fields[index]) for index in (6,7,8,9))
        fields[6:10]=[str(left+(xx-12)//4),str(top+(yy-12)//4),str((width+3)//4),str((height+3)//4)]
        rows.append(fields)
    return rows

def observe_intents_header():
    rows,picture,bounds=public_rows(with_picture=True,with_geometry=True)
    verify_public_tab_frame(bounds)
    try:
        point=intents_header_target(rows,bounds)
    except RuntimeError:
        point=None
        for contrast in (False,True):
            retry=intents_header_ocr_rows(picture,bounds,contrast)
            try:point=intents_header_target(retry,bounds)
            except RuntimeError:continue
            break
        report.setdefault("nearIntentsHeaderOCR",[]).append({"capturedPixelsOnly":True,"window":list(bounds),"matched":point is not None})
        if point is None:
            verify_public_tab_frame(bounds)
            x,y,w,h=bounds
            path=REPORTS/(args.report_name+"-public-header.png")
            temporary=path.with_suffix(".png.tmp")
            try:
                picture.crop((x,y,x+w,y+77)).save(temporary,format="PNG")
                verify_public_tab_frame(bounds)
                temporary.replace(path)
            finally:temporary.unlink(missing_ok=True)
            report["nearIntentsPublicHeaderFailureImage"]=path.name
            raise RuntimeError("Near intents header lacked one exact ordered Import/Near intents pair in its own captured pixels")
    verify_public_tab_frame(bounds)
    return point,bounds,rows

def intents_public_form(rows,bounds):
    x,y,w,h=bounds
    headings=[box for box in address_phrase_bounds("Near intents",rows) if x<box[0]<box[2]<x+w and y+140<box[1]<box[3]<y+215]
    if len(headings)!=1:return False
    boxes=lambda label,low,high:[box for box in address_phrase_bounds(label,rows) if x<box[0]<box[2]<x+w and low<box[1]<box[3]<high]
    slippage=boxes("Maximum slippage",headings[0][3],y+h-31)
    if len(slippage)!=1:return False
    # The same wallet words legitimately appear again in unavailable-route
    # explanations below the form. Require the two actual selectors in order
    # above the final slippage row, and the two owned address labels below it.
    paying=boxes("Paying wallet",headings[0][3],slippage[0][1])
    receiving=boxes("Receiving wallet",headings[0][3],slippage[0][1])
    recipient=boxes("Receiving address",slippage[0][3],y+h-31)
    refund=boxes("Refund address",slippage[0][3],y+h-31)
    return (len(paying)==len(receiving)==len(recipient)==len(refund)==1
            and paying[0][3]<receiving[0][1]<slippage[0][1]
            and recipient[0][3]<refund[0][1])

def intents_form_markers(rows,bounds):
    # Bounded diagnostics include only authored static labels. Wallet addresses,
    # typed drafts, provider messages, raw OCR and pixels are never retained.
    x,y,w,h=bounds
    result=[]
    for label in ("Import","Near intents","Paying wallet","Receiving wallet","Maximum slippage","Receiving address","Refund address"):
        for box in address_phrase_bounds(label,rows):
            if x<box[0]<box[2]<x+w and y<box[1]<box[3]<y+h-31:
                result.append({"label":label,"box":list(box)})
    return result[:64]

def blur_intents_header_focus():
    # A keyboard focus outline can cause OCR to discard the text inside its
    # double rectangle. Confirm the form first, then click its observed inert
    # heading to return to pointer input before reading the header again.
    rows,_,bounds=public_rows(with_geometry=True)
    x,y,w,h=bounds
    headings=[box for box in address_phrase_bounds("Near intents",rows) if x<box[0]<box[2]<x+w and y+140<box[1]<box[3]<y+215]
    if len(headings)!=1:raise RuntimeError("Near intents body heading was not unique before inert focus reset")
    verify_public_tab_frame(bounds)
    box=headings[0];desktop.click((box[0]+box[2])//2,(box[1]+box[3])//2);desktop.park_pointer();time.sleep(.15)

def near_intents_campaign(secret):
    stage("Open exact Near intents header action independently of Exchange")
    point,bounds,rows=observe_intents_header()
    desktop.focus(desktop.wait("CryptoWallet")[0]);desktop.click(*point);desktop.park_pointer()
    def form_visible():
        rows,_,bounds=public_rows(with_geometry=True)
        report["nearIntentsFormPublicLabels"]=intents_form_markers(rows,bounds)
        return intents_public_form(rows,bounds)
    wait(form_visible)
    if desktop.secret_window():raise PrivateWindowVisible("Near intents navigation requested payment authority")
    # Actual button focus retains normal keyboard activation. Its repeat opens
    # the same Go-owned page without a secondary window or economic action.
    desktop.key("Return");desktop.key("Return");wait(form_visible)
    blur_intents_header_focus()
    if len([window for window,title in desktop.windows() if title.startswith("CryptoWallet")])!=1:
        raise RuntimeError("Near intents created a duplicate wallet window")
    _,bounds,rows=observe_intents_header()
    if public_tab_point("Exchange","root",rows,bounds):raise RuntimeError("Near intents opened Exchange")
    click("Main wallet",top=True);click("Account 0",top=True);wait(account_overview_visible)
    point,bounds,_=observe_intents_header();desktop.click(*point)
    wait(form_visible)
    click("Lock wallet",top=True)
    wait(lambda:"Unlock local wallet" in text())
    rows,_,bounds=public_rows(with_geometry=True)
    header=[box for box in address_phrase_bounds("Near intents",rows) if bounds[1]<box[1]<box[3]<bounds[1]+77]
    if header:raise RuntimeError("Locked page retained Near intents authority")
    unlock_with_enter(secret)
    point,bounds,_=observe_intents_header();desktop.click(*point)
    wait(form_visible)
    if desktop.secret_window():raise PrivateWindowVisible("Reopening Near intents requested approval")
    report["nearIntentsNavigation"]={"exactHeader":"Near intents","alongsideImport":True,"exchangeOpened":False,"ownedReceiveAndRefundControls":True,"repeatedKeyboardSinglePage":True,"rootReturn":True,"lockUnlock":True,"providerSuccessOrQuoteFabricated":False,"fundedExecution":"NOT_RUN"}
    passed("Near intents opens from its unique header button, retains one owned form through keyboard repeats/root return and requires ordinary unlock")
    click("Main wallet",top=True);click("Account 0",top=True);wait(account_overview_visible)

def exchange_automatic_swap_focused_campaign():
    stage("Verify default five-step navigation and lazy Deposit inventory")
    click("Exchange",top=True);scroll_public(4,35)
    def initial_manual_visible():
        visible=text()
        return "Bybit Exchange" in visible and "Deposit to Funding" in visible and "Connect your Bybit account in Settings" in visible
    wait(initial_manual_visible)
    rows,_,bounds=public_rows(with_geometry=True)
    navigation={str(step):list(exchange_step_target(step,rows,bounds)) for step in (1,2,3,4,5)}
    observe_exchange_inventory(1)
    stage("Verify lazy Withdraw inventory without loading the catalogue")
    scroll_public(4,35);click_exchange_step(5,"Withdraw to wallet")
    observe_exchange_inventory(5)
    stage("Verify disconnected Recent swaps on the manual Swap step")
    scroll_public(4,35);click_exchange_step(3,"Swap on Spot")
    scroll_to_public_words("Recent swaps")
    scroll_to_public_words("Connect Bybit to load recent swaps")
    if desktop.secret_window():raise PrivateWindowVisible("Reading recent swaps requested authority")
    report["exchangeSwapHistoryUI"]={"recentSwapsSection":True,"disconnectedStateExplicit":True,"providerRecordsOrBalancesFabricated":False,"authenticatedRecentSwaps":"NOT_RUN"}
    report["automaticSwapFocusedManualUI"]={"defaultScreen":"Step-by-Step","fiveNavigationTargets":navigation,"networkCatalogueLoadedByDefault":False,"networkCatalogueLoadSteps":[1,5],"legacyFullDraftMatrix":"NOT_RUN in focused mode","credentialsOrPayments":False}
    passed("Focused manual navigation retains five steps, explicit catalogue Load controls and honest disconnected Recent swaps")
    exchange_automatic_swap_campaign()

def account_layout_campaign(secret,installation,home):
    stage("Inspect account overview without the removed group selector")
    click("Account 0",top=True);scroll_public(4,35);wait(account_overview_visible)
    rows,picture,geometry=public_rows(with_picture=True,with_geometry=True)
    visible=" ".join(row[11] for row in rows)
    if "Account group" in visible or "Refresh wallet state" in visible or "Lock wallet" in visible:
        raise RuntimeError("Account overview retained removed selector or text utility buttons")
    if public_words_position("Balance",rows) is None or "~" in visible:
        raise RuntimeError("Account balance label retained approximate formatting")
    report["accountHeader"]=account_header_observation(rows,picture,geometry)
    point,rect=table_refresh_target(rows,picture,geometry)
    desktop.click(*point);desktop.park_pointer();time.sleep(.3)
    if desktop.secret_window():raise RuntimeError("Read-only table Refresh requested approval")
    report["accountTableRefresh"]={"rectangle":list(rect),"preparedOrSent":False}
    passed("Actual account overview omits its group selector, uses Balance, and exposes nine-network/header utility icons plus a table Refresh icon")
    click("Ethereum");wait(lambda:wallet_page_visible());scroll_public(4,35)
    main_address=request_receive_copy()
    rows,picture,geometry=public_rows(with_picture=True,with_geometry=True)
    report["accountWalletChildTabs"]=[wallet_child_tab_observation(rows,geometry)]
    report["walletActionRows"]={"Ethereum":action_row_targets(rows,("Send","Track new token","Hide wallet"))}
    passed("Actual Ethereum wallet opens under the account's child-tab row with Send, Track and Hide on one line")
    click("Send");wait(lambda:public_words_position("Recipient address"))
    def fill(label,value):
        point=public_words_position(label)
        if not point:raise RuntimeError("Public send input label missing: "+label)
        desktop.click(point[0],point[1]+40);desktop.key("a",ctrl=True)
        desktop.type(value) if value else desktop.key("BackSpace")
        desktop.park_pointer();time.sleep(.35)
    fill("Recipient address","astro-stakers.poolv1.near")
    wait(lambda:"Enter a valid recipient address for Ethereum" in text())
    report["invalidRecipientGeometry"]=observe_invalid_recipient_geometry()
    fill("Amount","1e3")
    wait(lambda:"Enter a positive decimal amount with at most 18 decimal places" in text())
    title=public_words_position("Send ETH")
    if not title:raise RuntimeError("Native Send heading missing before invalid-amount geometry")
    desktop.click(*title);desktop.park_pointer();time.sleep(.2)
    errors=[]
    for contrast in (False,True):
        observed,picture,bounds=public_rows(contrast=contrast,with_picture=True,with_geometry=True)
        try:
            report["invalidAmountMaxGeometry"]=send_amount_geometry(observed,picture,bounds,value_text="1e3")
            break
        except RuntimeError as error:errors.append(str(error))
    else:raise RuntimeError("Invalid-amount feedback moved Max away from its input: "+"; ".join(errors))
    for invalid,feedback in (("-1","positive decimal"),("NaN","positive decimal"),("0","greater than zero"),("1.0000000000000000001","positive decimal")):
        fill("Amount",invalid);wait(lambda:feedback in text())
        if desktop.secret_window() or "Prepared payment" in text():raise RuntimeError("Invalid draft requested payment authority")
    visible=text()
    if "Enter a valid recipient and amount to estimate" in visible or "Chain history loading was paused for your action" in visible:
        raise RuntimeError("Removed advisory copy remained visible")
    fill("Recipient address","0x"+"2"*40);fill("Amount","")
    if "valid recipient address" in text():raise RuntimeError("Compatible EVM recipient retained an invalid-address error")
    click("Send");wait(lambda:"Recipient address" not in text())
    report["sendInputValidation"]={"network":"ethereum-mainnet","foreignRecipientRejected":True,"invalidDecimalsRejected":["1e3","-1","NaN","0","19 fractional digits"],"preparedOrSent":False}
    passed("Actual Send rejects a foreign-format recipient and invalid decimal drafts inline without confirmation, RPC-success fabrication or payment authority")
    add_next_account("Account 1")
    click("Account 1",top=True);scroll_public(4,35);wait(account_overview_visible)
    if "Account group" in text():raise RuntimeError("New account overview retained the removed group selector")
    click("Ethereum");wait(lambda:wallet_page_visible());scroll_public(4,35)
    second_address=request_receive_copy()
    if main_address==second_address:raise RuntimeError("Two derived account groups shared the same Ethereum identity")
    for title,expected in (("Account 0",main_address),("Account 1",second_address)):
        click(title,top=True);scroll_public(4,35);wait(account_overview_visible)
        rows,_,geometry=public_rows(with_picture=True,with_geometry=True)
        report["accountWalletChildTabs"].append(wallet_child_tab_observation(rows,geometry))
        click("Ethereum",top=True);wait(lambda:wallet_page_visible());scroll_public(4,35)
        if request_receive_copy()!=expected:raise RuntimeError("Switching parent account selected another group's wallet")
    report["accountHierarchy"]={"parentGroups":2,"walletChildrenPerVisibleParent":1,"distinctEthereumIdentities":True,"switchesRetainExactCopiedIdentity":True,"preparedOrSent":False}
    passed("Two deterministic account groups keep independent wallet subtabs and exact fresh native-copied identities when switching parents")
    stage("Rename actual child and parent tabs through pointer and keyboard context menus")
    rename_tab("ETH · Ethereum","wallet","Ether reserve",keyboard=True)
    rename_tab("Account 1","group","Savings")
    delete_tab("Ether reserve","wallet",accept=False)
    if request_receive_copy()!=second_address:raise RuntimeError("Cancelled tab deletion changed the exact wallet identity")
    passed("Tab-name context menus support keyboard/pointer Rename and backend Delete cancellation without a storage-password prompt or identity change")
    stage("Persist encrypted account and wallet labels through a real application exit")
    close_gracefully();launch(installation,home);unlock_with_enter(secret)
    wait(lambda:public_tab_point("Savings","group"))
    click("Savings",top=True);scroll_public(4,35);wait(account_overview_visible)
    click("Ethereum");wait(lambda:wallet_page_visible());scroll_public(4,35)
    wait(lambda:public_tab_point("Ether reserve","wallet"))
    if request_receive_copy()!=second_address:raise RuntimeError("Restarted renamed wallet changed its exact copied identity")
    report["tabMetadataRestart"]={"groupName":"Savings","walletName":"Ether reserve","exactCopiedIdentityRetained":True,"realGracefulRestart":True}
    passed("Encrypted parent/child names persist through actual exit/restart/Unlock and preserve the exact derived receive address")
    stage("Archive and restore a child, then archive its parent without reusing its index")
    delete_tab("Ether reserve","wallet")
    click("Settings",top=True);click_settings_subtab("Wallet")
    label=wait(lambda:public_words_position("Show hidden wallets"))
    desktop.click(*label);desktop.park_pointer();time.sleep(.3)
    click("Savings",top=True);scroll_public(4,35);wait(account_overview_visible)
    click("Ethereum");wait(lambda:wallet_page_visible());scroll_public(4,35)
    wait(lambda:public_tab_point("Ether reserve","wallet"))
    if request_receive_copy()!=second_address:raise RuntimeError("Show hidden wallets did not restore the archived identity")
    click("Settings",top=True);click_settings_subtab("Wallet")
    label=wait(lambda:public_words_position("Show hidden wallets"));desktop.click(*label);desktop.park_pointer();time.sleep(.3)
    delete_tab("Savings","group",accept=False)
    delete_tab("Savings","group")
    close_gracefully();launch(installation,home);unlock_with_enter(secret)
    if public_tab_point("Savings","group"):raise RuntimeError("Archived account group returned after restart")
    report["archivedGroupRestart"]={"hiddenAfterRealRestart":True}
    add_next_account("Account 2")
    click("Account 2",top=True);scroll_public(4,35);wait(account_overview_visible)
    click("Ethereum");wait(lambda:wallet_page_visible());scroll_public(4,35)
    third_address=request_receive_copy()
    if third_address in (main_address,second_address):raise RuntimeError("Automatic account creation reused a stored or archived identity")
    report["tabArchiveRestore"]={"childRestoredWithSameAddress":True,"parentCancelledThenArchived":True,"nextVisibleAccount":"Account 2","archivedIndexNotReused":True,"threeDistinctEthereumIdentities":True,"preparedOrSent":False}
    passed("Confirmed Delete archives the exact child/parent, Show hidden restores its identity, and account creation skips the archived index")
    stage("Validate disconnected Exchange amounts and slippage without authentication or API effects")
    exchange_input_campaign()
    click("Main wallet",top=True)
    click("Account 0",top=True);scroll_public(4,35)
    click("Base");wait(lambda:wallet_page_visible());scroll_public(4,35)
    rows=public_rows();report["walletActionRows"]["Base"]=action_row_targets(rows,("Send","Track new token","Refresh token discovery","Hide wallet"))
    click("Account 0",top=True);scroll_public(4,35)
    click("TON");wait(lambda:wallet_page_visible());scroll_public(4,35)
    rows=public_rows();report["walletActionRows"]["TON"]=action_row_targets(rows,("Send","Refresh contract status","Hide wallet"))
    passed("Base token discovery and TON contract refresh remain on their single Send/Hide action rows, with Copy/QR beside each address")
    click("Lock wallet",top=True);wait(lambda:"Unlock local wallet" in text())
    unlock_with_enter(secret)
    passed("Header Lock works from a wallet page and ordinary Enter unlock restores the account overview")

def account_recovery_campaign(secret,installation,home):
    stage("Recover existing deterministic account index zero without duplicating wallets")
    click("Account 0",top=True);scroll_public(4,35);wait(account_overview_visible)
    click("Ethereum");wait(wallet_page_visible);scroll_public(4,35)
    main_address=request_receive_copy()
    def recover(start,count,accept=True,invalid=False):
        click("Main wallet",top=True);scroll_public(4,35)
        for label,value in (("Recover indexes from",str(start)),("Number of indexes",str(count))):
            point=scroll_to_public_words(label)
            desktop.click(point[0],point[1]+40);desktop.key("a",ctrl=True);desktop.type(value);desktop.park_pointer();time.sleep(.2)
        click("Recover deterministic accounts",last=True)
        if invalid:return
        prefix="Recover bounded account index range"
        desktop.wait(prefix,30)
        summary=" ".join(row[11] for row in private_rows(prefix))
        if not re.search(r"indices\s+"+str(start)+r"\s+through\s+"+str(start+count-1)+r"\b",summary,re.I):raise RuntimeError("Recovery did not confirm the exact requested index range")
        del summary
        if accept:desktop.accept(prefix)
        else:desktop.focus(desktop.wait(prefix)[0]);desktop.key("Escape")
        wait(lambda:not desktop.secret_window(),30)
    recover(0,1)
    if public_tab_point("Account 1","group"):raise RuntimeError("Existing range recovery derived an unwanted second group")
    click("Account 0",top=True);click("Ethereum",top=True);wait(wallet_page_visible);scroll_public(4,35)
    if request_receive_copy()!=main_address:raise RuntimeError("Existing account recovery changed its exact native-copied identity")
    passed("Actual existing-range recovery confirms index zero and succeeds without duplicating wallets or changing their copied identity")
    stage("Show invalid recovery bounds in a persistent complete error dialog")
    recover(0,21,invalid=True)
    acknowledge_error(("ACCOUNT_RECOVERY_INVALID_RANGE",),"Recover deterministic accounts",("1 through 20","last index"),persistent=True)
    passed("Invalid recovery shows operation, exact safe code and full bounded-range reason in a dialog that outlives the informational timeout")
    stage("Recover a missing index, then archive and recover the same named group")
    recover(0,2);wait(lambda:public_tab_point("Account 1","group"))
    click("Account 1",top=True);scroll_public(4,35);wait(account_overview_visible)
    click("Ethereum");wait(wallet_page_visible);scroll_public(4,35)
    second_address=request_receive_copy()
    if second_address==main_address:raise RuntimeError("New recovered index reused the first account identity")
    rename_tab("Account 1","group","Recovery reserve")
    delete_tab("Recovery reserve","group")
    recover(1,1);wait(lambda:public_tab_point("Recovery reserve","group"))
    click("Recovery reserve",top=True);scroll_public(4,35);wait(account_overview_visible)
    click("Ethereum");wait(wallet_page_visible);scroll_public(4,35)
    if request_receive_copy()!=second_address:raise RuntimeError("Archived recovery changed the stored group's exact copied identity")
    passed("Actual recovery derives missing wallets, restores an archived named group and retains its original copied Ethereum address")
    stage("Cancel another bounded recovery without an error or a new group")
    recover(2,1,accept=False)
    wait(lambda:public_status_contains("Request cancelled."))
    if public_tab_point("Account 2","group"):raise RuntimeError("Cancelled recovery created another account")
    passed("User-declined recovery remains informational and creates neither an error dialog nor another account")
    stage("Restart and unlock the recovered named account")
    close_gracefully();launch(installation,home)
    wait(lambda:"Unlock local wallet" in text())
    desktop.focus(desktop.wait("CryptoWallet")[0]);desktop.key("Return")
    desktop.wait("Unlock local wallet",30)
    desktop.inputs("Unlock local wallet",["PUBLIC-TEST-wrong-password-only"])
    desktop.accept("Unlock local wallet")
    acknowledge_error(("AUTHENTICATION_FAILED",),"Unlocking wallet",("were not accepted",))
    wait(lambda:"Unlock local wallet" in text())
    passed("A rejected password produces one complete authentication error dialog and leaves the encrypted wallet locked")
    unlock_with_enter(secret)
    wait(lambda:public_tab_point("Recovery reserve","group"))
    click("Recovery reserve",top=True);scroll_public(4,35);wait(account_overview_visible)
    click("Ethereum");wait(wallet_page_visible);scroll_public(4,35)
    if request_receive_copy()!=second_address:raise RuntimeError("Recovered named group changed after encrypted restart")
    report["deterministicRecovery"]={"existingRangeIdempotent":True,"invalidRangeDialog":True,"missingIndexDerived":True,"archivedGroupRestored":True,"encryptedNameRetained":True,"exactNativeClipboardIdentityRetained":True,"cancelCreatesNoGroupOrError":True,"restartVerified":True,"additionalPasswordDuringRecovery":False,"preparedOrSent":False}
    passed("Recovered visibility, encrypted local name and original receive identity survive a real exit/restart/Unlock")

def history_layout_campaign():
    stage("Check header-only utility icons, wallet-only tabs and left-side version")
    window,_=desktop.wait("CryptoWallet");x,y,w,h=desktop.geometry(window)
    rows,picture,geometry=public_rows(with_picture=True,with_geometry=True)
    icons=utility_icon_targets(rows,picture,geometry)
    top=[row for row in rows if y+77<int(row[7])<y+145]
    if any(public_words_position(label,top) for label in ("Settings","Address book","Exchange")):
        raise RuntimeError("Utility controls still share the wallet tab row")
    versions=[row for row in rows if re.fullmatch(r"\d+\.\d+\.\d+(?:[-+][A-Za-z0-9.-]+)?",row[11]) and y<int(row[7])<y+77]
    if len(versions)!=1 or int(versions[0][6])+int(versions[0][8])>=x+w//2:
        raise RuntimeError("Application version was not uniquely visible at the header left")
    report["historyLayoutTabs"]={"utilityIcons":{label:list(rect) for label,rect in icons.items()},"utilityIconsAboveWalletTabs":True,"versionAtLeft":True,"windowWidth":w}
    passed("Actual header has Exchange, Address book and rightmost Settings icons above the wallet-only tab row, with version at the left")
    def expanded_content(page):
        picture=public_picture()
        point=(x+w-50,y+330)
        if picture.getpixel(point)!=palette()["surface"]:
            raise RuntimeError("Content panel did not extend across the available window: "+page)
        report.setdefault("expandedContent",[]).append({"page":page,"point":list(point),"pixel":list(picture.getpixel(point)),"windowWidth":w})
    stage("Read actual Ethereum history table on offline profile")
    click("Ethereum");wait(lambda:wallet_page_visible())
    expanded_content("Wallet")
    scroll_to_public_words("Transaction history")
    # Finding the section heading at the viewport's bottom does not yet make
    # its following error disclosure or table visible. Scroll the actual page
    # until both are independently readable in the same public capture.
    for _ in range(12):
        rows=public_rows();visible=" ".join(row[11] for row in rows)
        if "Chain history is unavailable" in visible and all(public_words_position(title,rows) for title in ("Date and time","Source","Destination","Amount","Explorer","Comment","Status")):break
        scroll_public(5,2)
    else:raise RuntimeError("Complete seven-column transaction header and offline scope were not visible")
    report["historyLayoutColumns"]={"count":7,"windowWidth":w,"nativeAndTrackedScope":True}
    passed("Actual wallet bottom shows all seven history columns without inventing an offline transfer")
    history_icon_campaign()
    scroll_public(4,50)
    click("Exchange",top=True)
    wait(lambda:"Bybit Exchange" in text())
    expanded_content("Exchange")
    def select_provider(index,title,settings=False):
        rows=public_rows()
        minimum=y+(240 if settings else 145)
        candidates=[row for row in rows if row[11]=="Exchange" and minimum<int(row[7])<y+h-31]
        if not candidates:raise RuntimeError("Exchange selector label missing")
        label=min(candidates,key=lambda row:int(row[7]))
        desktop.click(int(label[6])+35,int(label[7])+int(label[9])//2+40)
        desktop.key("Home")
        for _ in range(index):desktop.key("Down")
        desktop.key("Return");desktop.park_pointer()
        wait(lambda:title in text())
        if desktop.secret_window():raise RuntimeError("Read-only provider selection asked for credentials or spending approval")
    for index,name in ((1,"Binance"),(2,"KuCoin"),(0,"Bybit")):
        stage("Select actual "+name+" Exchange")
        select_provider(index,name+" Exchange")
        wait(lambda:"Connect your "+name+" account in Settings" in text())
        passed("Actual "+name+" selection is acknowledged and remains disconnected without credentials or payments")
    click("Settings",top=True)
    scroll_public(4,50)
    click_settings_subtab("Exchange")
    wait(lambda:"Bybit connection" in text())
    select_provider(2,"KuCoin connection",settings=True)
    if "KuCoin also requires" not in text():raise RuntimeError("KuCoin API-passphrase requirement missing")
    passed("Settings Exchange independently selects KuCoin and explains its separate API passphrase")
    stage("Open Settings Wallet subtab")
    # The subtab precedes the explanatory prose's ordinary word "wallet".
    click_settings_subtab("Wallet")
    wait(lambda:"Wallet settings" in text())
    expanded_content("Settings")
    stage("Open Settings Appearance subtab")
    click("Appearance")
    wait(lambda:"Font size" in text())
    assert_selected_subtab("Appearance","Wallet")
    if "Journal" in [item[11] for item in public_rows()]:
        raise RuntimeError("Removed Journal settings tab is still visible")
    passed("Settings Wallet and Appearance remain accessible with an explicit selected tab and no Journal page")
    stage("Configure a selected owned network from Settings Networks without storing a provider")
    click("Networks")
    wait(lambda:public_words_position("Trusted RPC connections"))
    assert_selected_subtab("Networks","Wallet")
    choose_public_option("Network",1)
    # Options are sorted by their visible network names; Arbitrum One is the
    # second supported mainnet after Aptos, independently checked by the actual dialog.
    click("Configure trusted RPC")
    title="Configure trusted RPC for arbitrum-mainnet"
    desktop.wait(title,30)
    geometry=desktop.inputs(title,["","","",""])
    if geometry["fieldCount"]!=4:raise RuntimeError("Selected network RPC dialog omitted its complete endpoint/credentials form")
    desktop.focus(desktop.wait(title)[0]);desktop.key("Escape")
    wait(lambda:not desktop.secret_window(),30)
    if not public_words_position("Trusted RPC connections"):raise RuntimeError("Cancelling RPC configuration left Settings Networks")
    report["rpcSettingsNavigation"]={"settingsSubtab":"Networks","network":"arbitrum-mainnet","fields":4,"cancelledWithoutSave":True,"preparedOrSent":False}
    passed("Settings Networks selects an owned chain and opens its scoped four-field trusted-RPC dialog; Cancel saves no provider and sends nothing")
    stage("Open expanded Address book page")
    click("Address book",top=True)
    wait(lambda:"Save address" in text() and public_words_position("Name"))
    expanded_content("Address book")
    passed("Actual wallet, Exchange, Settings and Address book content reaches the available window width")

def history_icon_targets(rows,picture,geometry):
    x,y,w,h=geometry
    headings=address_phrase_bounds("Transaction history",rows)
    headings=[box for box in headings if x<box[0]<box[2]<x+w and y+145<box[1]<box[3]<y+h-32]
    if len(headings)!=1:raise RuntimeError("History heading was not uniquely visible")
    heading=headings[0];cy=(heading[1]+heading[3])//2
    icons=public_icon_rectangles(picture,(heading[2]+5,max(y,cy-32),x+w-12,min(y+h-31,cy+33)))
    icons=sorted((rect for rect in icons if abs((rect[1]+rect[3])//2-cy)<=12),key=lambda rect:rect[0])
    if len(icons)!=2:raise RuntimeError("History heading did not have complete Refresh and Info icons")
    return dict(zip(("Refresh history","History information"),icons))

def history_icon_campaign():
    stage("Inspect actual history information disclosure and icon refresh")
    scroll_public(4,50)
    scroll_to_public_words("Transaction history")
    rows,picture,geometry=public_rows(with_picture=True,with_geometry=True)
    icons=history_icon_targets(rows,picture,geometry)
    # The explanatory provider scope must be absent from ordinary page text;
    # the exact text is supplied by Go only when the disclosure is opened.
    hidden=("Address-indexed native and tracked ERC-20 history","Token runtime/precision")
    visible=" ".join(row[11] for row in rows)
    if any(value in visible for value in hidden):raise RuntimeError("Long provider scope is still expanded on the ordinary wallet page")
    rect=icons["History information"]
    desktop.click((rect[0]+rect[2])//2,(rect[1]+rect[3])//2);desktop.park_pointer()
    wait(lambda:public_words_position("Transactions combine checked"))
    if desktop.secret_window():raise RuntimeError("History scope opened a secret or approval dialog")
    info_rows=public_rows();info_visible=" ".join(row[11] for row in info_rows)
    if not any(value in info_visible for value in ("Transactions combine checked chain observations","Address-indexed native","Historical activity")):
        raise RuntimeError("History Info did not disclose the current provider scope")
    desktop.key("Escape")
    wait(lambda:not public_words_position("Transactions combine checked"))
    rows,picture,geometry=public_rows(with_picture=True,with_geometry=True)
    rect=history_icon_targets(rows,picture,geometry)["Refresh history"]
    desktop.click((rect[0]+rect[2])//2,(rect[1]+rect[3])//2);desktop.park_pointer()
    wait(lambda:public_words_position("Chain history is unavailable"),45)
    if desktop.secret_window() or "Prepared payment" in text():raise RuntimeError("Read-only history refresh requested a transaction approval")
    report["historyIcons"]={"measuredRefreshAndInfo":True,"scopeInitiallyCollapsed":True,"scopeShownOnInfo":True,"escapeClosesInfo":True,"refreshWithoutApproval":True,"fabricatedResponse":False}
    passed("History Info reveals its bounded provider scope and closes with Escape; the adjacent Refresh icon performs an honest offline read without approval")

def near_section_targets(rows):
    # Only the complete Wallet/Staking navigation pair may select a section.
    # The management action Hide wallet is a different complete phrase even
    # when it appears earlier in OCR order on the same wallet page.
    wallets=[];staking=[]
    for index,row in enumerate(rows):
        if row[11].lower()=="wallet":
            previous=rows[index-1] if index else None
            if (previous is not None and previous[11].lower()=="hide" and previous[1:5]==row[1:5]
                and 0<=int(row[6])-int(previous[6])-int(previous[8])<=60
                and abs(int(previous[7])-int(row[7]))<=6):continue
            wallets.append(row)
        if row[11].lower()=="staking":staking.append(row)
    pairs=[]
    for wallet in wallets:
        for stake in staking:
            # NEAR Wallet · Staking is the selected page's complete heading,
            # not a second navigation row. OCR can split its words across
            # blocks; use the complete adjacent same-baseline phrase only.
            heading=False
            for near in rows:
                if near[11].casefold()!="near" or abs(int(near[7])-int(wallet[7]))>8 or abs(int(stake[7])-int(wallet[7]))>8:continue
                left,right=int(near[6]),int(stake[6])+int(stake[8])
                if not 0<=int(wallet[6])-left-int(near[8])<=60:continue
                phrase=sorted((row for row in rows if abs(int(row[7])-int(wallet[7]))<=8 and left<=int(row[6]) and int(row[6])+int(row[8])<=right),key=lambda row:int(row[6]))
                if any(not 0<=int(b[6])-int(a[6])-int(a[8])<=60 for a,b in zip(phrase,phrase[1:])):continue
                if re.findall(r"\w+"," ".join(row[11] for row in phrase).casefold())==["near","wallet","staking"]:
                    heading=True;break
            if heading:continue
            if (abs(int(wallet[7])-int(stake[7]))<=8
                and 0<=int(stake[6])-int(wallet[6])-int(wallet[8])<=160):
                pairs.append({"Wallet":(int(wallet[6])+int(wallet[8])//2,int(wallet[7])+int(wallet[9])//2),
                              "Staking":(int(stake[6])+int(stake[8])//2,int(stake[7])+int(stake[9])//2)})
    return pairs[0] if len(pairs)==1 else None

def near_navigation_state(rows):
    # Inspect only fixed public markers, never retain the OCR payload. A Copy
    # address button on another wallet is insufficient: require NEAR's own
    # heading and its Wallet/Staking pair on one content-navigation row.
    _,main_y,_,_=desktop.geometry(desktop.wait("CryptoWallet")[0])
    content=[row for row in rows if int(row[7])>main_y+145]
    visible=" ".join(row[11] for row in content)
    lines={}
    for row in content:
        lines.setdefault(tuple(row[1:5]),[]).append(row[11])
    # The displayed middle dot is commonly recognized as a dash. Ignore
    # punctuation only, preserving all three exact words on one OCR line.
    heading=any(re.findall(r"[a-z]+"," ".join(line).lower())==["near","mainnet","near"]
                for line in lines.values())
    sections=near_section_targets(content)
    state={"mainAccount":account_overview_visible(content),
           "nearHeading":heading,
           "copyAddress":not account_overview_visible(content) and public_words_position("Receive address",content) is not None,
           "nearSections":sections is not None,
           "validator":public_words_position("AstroStakers",content) is not None,
           "contract":public_words_position("astro-stakers.poolv1.near",content) is not None}
    state["wallet"]=state["nearHeading"] and state["copyAddress"] and state["nearSections"]
    state["staking"]=state["wallet"] and state["validator"] and state["contract"]
    return state

def near_contract_crop(rows,picture):
    # Locate the read-only public address below its unique Exact contract
    # label, not the editable pool field or the owned receive address. Rows and
    # pixels come from one immutable, guard-checked public capture.
    window,_=desktop.wait("CryptoWallet")
    x,y,w,h=desktop.geometry(window)
    matches=[]
    for index,row in enumerate(rows[:-1]):
        second=rows[index+1]
        if row[11]=="Exact" and second[11]=="contract" and row[1:5]==second[1:5] and int(row[7])>y+145:
            matches.append((row,second))
    if len(matches)>1:raise RuntimeError("Public staking contract label was ambiguous")
    if not matches:return None
    first,last=matches[0]
    if int(first[6])<x+32 or int(last[6])+int(last[8])>x+w-32:return None
    left=max(x+32,int(first[6])-3)
    top=max(int(row[7])+int(row[9]) for row in (first,last))+2
    bounds=(left,top,min(left+523,x+w-32),top+52)
    if bounds[2]<=bounds[0] or bounds[3]>y+h-33 or bounds[2]>picture.width or bounds[3]>picture.height:return None
    return picture.crop(bounds),bounds

def decode_near_contract(picture,deadline):
    # A whole-display sparse-text pass can misread poolv1 as poolvl on the
    # Ubuntu24 Tesseract/font combination. Decode the isolated actual public
    # line, without a character whitelist, supplied dictionary or 1/l rewrite.
    # Only whitespace segmentation may change; every other byte must match.
    expected="astro-stakers.poolv1.near"
    gray=picture.convert("L")
    if appearance["theme"]=="dark":gray=ImageOps.invert(gray)
    for scale in (1,3):
        remaining=deadline-time.monotonic()
        if remaining<=0:return False
        prepared=gray.resize((gray.width*scale,gray.height*scale),Image.Resampling.LANCZOS)
        prepared=ImageOps.expand(prepared,border=12*scale,fill=255)
        data=io.BytesIO();prepared.save(data,format="PNG")
        raw=subprocess.check_output(["tesseract","stdin","stdout","--psm","7"],input=data.getvalue(),stderr=subprocess.DEVNULL,timeout=min(10,remaining))
        candidate="".join(raw.decode("utf-8",errors="replace").split())
        matched=candidate==expected
        report.setdefault("nearContractOCR",[]).append({"scale":scale,"psm":7,"matched":matched,"recognizedBytes":len(candidate.encode()),"recognizedSHA256":hashlib.sha256(candidate.encode()).hexdigest()})
        if matched:return True
    return False

def verify_near_public_contract(deadline):
    # Navigation has already reached this exact NEAR/Staking page. Move only
    # its public scroll position if the read-only line is below the viewport;
    # do not re-click Staking or any transaction control while decoding it.
    for _ in range(4):
        if time.monotonic()>=deadline:return False
        rows,picture=public_rows(with_picture=True)
        captured=near_contract_crop(rows,picture)
        if captured:
            line,bounds=captured
            report["nearContractPublicRegion"]={"bounds":list(bounds),"size":list(line.size)}
            if decode_near_contract(line,deadline):return True
            # This immutable crop was classified/captured before OCR under the
            # same X11 guard. It contains only the anchored public contract
            # line, never a whole window, address table or private prompt.
            path=REPORTS/(args.report_name+"-near-public-contract.png")
            line.save(path)
            report["nearContractPublicRegion"]["failureArtifact"]=path.name
            report["nearContractPublicRegion"]["failureArtifactSHA256"]=hashlib.sha256(path.read_bytes()).hexdigest()
            return False
        scroll_public(5,2)
    return False

def wait_near_navigation(target, seconds=45):
    # Only these two idempotent public navigation actions may be repeated.
    # An asynchronous balance snapshot can supersede a pointer event; inspect
    # the actual resulting page before another attempt. This helper cannot
    # prepare, approve, refresh, sign, send, trade or withdraw anything.
    if target not in ("wallet","staking"):
        raise RuntimeError("Unexpected read-only NEAR navigation target")
    deadline=time.monotonic()+seconds
    next_click=0
    observed=report.setdefault("nearNavigation",{}).setdefault(target,{"attempts":0})
    while time.monotonic()<deadline:
        if app is not None and app.poll() is not None:
            raise RuntimeError("Owned native wallet exited during NEAR navigation")
        if desktop.secret_window():
            raise PrivateWindowVisible("Unexpected private prompt during read-only NEAR navigation")
        rows=public_rows()
        state=near_navigation_state(rows)
        observed["observed"]=state
        save()
        if target=="staking" and state["wallet"] and state["validator"]:
            stage("Verify exact read-only public NEAR staking contract")
            state["contract"]=verify_near_public_contract(deadline)
            state["staking"]=state["contract"]
            save()
            if not state["contract"]:
                raise RuntimeError("Complete public NEAR staking contract could not be verified exactly")
            return
        if state[target]:return
        # Never select Staking until the exact NEAR Wallet is observed. Never
        # select another wallet or act on an unexpected page with its address.
        allowed=state["mainAccount"] and not state["copyAddress"] if target=="wallet" else state["wallet"]
        if allowed and time.monotonic()>=next_click:
            _,main_y,_,_=desktop.geometry(desktop.wait("CryptoWallet")[0])
            content=[row for row in rows if int(row[7])>main_y+145]
            point=public_words_position("NEAR",content) if target=="wallet" else (near_section_targets(content) or {}).get("Staking")
            if point:
                # One pointer event from this guarded observation, not click()'s
                # independent multi-OCR retry loop inside another deadline.
                if desktop.secret_window():
                    raise PrivateWindowVisible("Unexpected private prompt before NEAR navigation input")
                desktop.focus(desktop.wait("CryptoWallet")[0])
                desktop.click(*point)
                observed["attempts"]+=1
                desktop.park_pointer()
                next_click=time.monotonic()+.75
        time.sleep(.1)
    raise RuntimeError("Read-only NEAR "+target+" navigation exceeded its bounded deadline")

def public_picture():
    # Apply the same atomic public-window allowlist before every appearance
    # sample. These images never leave RAM or become failure attachments.
    desktop.grab_server()
    try:
        mod.X.XSync(desktop.d,0)
        if desktop.secret_window():raise PrivateWindowVisible("Refusing public appearance pixels while a private prompt is visible")
        return desktop.image().convert("RGB")
    finally:
        desktop.ungrab_server()

def observe_appearance(name, private_prefix=None):
    if private_prefix:
        window,_=desktop.wait(private_prefix,30)
        private_primary(private_prefix)
        x,y,w,h=desktop.prompt_geometry(private_prefix)
        picture=desktop.image().convert("RGB")
        observed={"surface":picture.getpixel((x+w//2,y+8))}
    else:
        window,_=desktop.wait("CryptoWallet",30)
        x,y,w,h=desktop.geometry(window)
        picture=public_picture()
        observed={"page":picture.getpixel((x+8,y+h-65)),"chrome":picture.getpixel((x+w-8,y+15))}
    if any(color!=palette()[key] for key,color in observed.items()):
        raise RuntimeError("Actual wallet colors did not match selected presentation preferences")
    row={"name":name,"theme":appearance["theme"],"fontSize":appearance["fontSize"],"colors":{key:list(value) for key,value in observed.items()}}
    if not private_prefix:
        words=public_rows()
        brand=next((row for row in words if row[11]=="CryptoWallet" and int(row[7])<y+77),None)
        if not brand:raise RuntimeError("Actual public brand font could not be measured")
        row["brandGlyphHeight"]=int(brand[9])
    report.setdefault("appearanceObservations",[]).append(row)
    return row

def settings_subtab_rows(rows,geometry):
    # A word such as Exchange can also appear in explanatory prose. Require
    # the complete ordered, same-baseline Settings navigation before input.
    x,y,w,h=geometry
    if min(x,y)<0 or x+w>1600 or y+h>1100:raise RuntimeError("Settings navigation exceeds the owned display")
    titles=("Wallet","Networks","Exchange","Appearance")
    candidates={title:[row for row in rows if row[11]==title
        and x<int(row[6])<int(row[6])+int(row[8])<x+w
        and y+145<int(row[7])<min(y+520,y+h-40)] for title in titles}
    for title in titles:
        if not candidates[title]:raise RuntimeError("Settings subtab was not uniquely visible: "+title)
    matches=[]
    for wallet in candidates["Wallet"]:
        same={title:[row for row in candidates[title] if abs(int(row[7])-int(wallet[7]))<=8] for title in titles}
        if any(not value for value in same.values()):continue
        if any(len(value)!=1 for value in same.values()):raise RuntimeError("Settings subtabs were not uniquely visible on their navigation row")
        complete={title:value[0] for title,value in same.items()}
        positions=[int(row[6]) for row in complete.values()]
        if positions!=sorted(set(positions)):raise RuntimeError("Settings navigation order was ambiguous")
        matches.append(complete)
    if not matches:raise RuntimeError("Settings tab labels did not share a navigation row")
    if len(matches)!=1:raise RuntimeError("Settings subtabs were not uniquely visible on one complete row")
    return matches[0]

def click_settings_subtab(title):
    rows,_,geometry=public_rows(with_picture=True,with_geometry=True)
    candidates=settings_subtab_rows(rows,geometry)
    if title not in candidates:raise RuntimeError("Unknown Settings subtab")
    row=candidates[title]
    if desktop.secret_window():raise PrivateWindowVisible("Unexpected dialog before Settings navigation")
    window,_=desktop.wait("CryptoWallet")
    if desktop.geometry(window)!=geometry:raise RuntimeError("Settings window moved before input")
    desktop.focus(window)
    desktop.click(int(row[6])+int(row[8])//2,int(row[7])+int(row[9])//2)
    desktop.park_pointer();time.sleep(.25)

def assert_selected_subtab(selected, other):
    rows=public_rows()
    candidates=settings_subtab_rows(rows,desktop.geometry(desktop.wait("CryptoWallet")[0]))
    picture=public_picture()
    colors={}
    for title,row in candidates.items():
        colors[title]=picture.getpixel((int(row[6])-9,int(row[7])+int(row[9])//2))
    report.setdefault("selectedSubtabs",[]).append({"selected":selected,"inactive":other,"theme":appearance["theme"],"colors":{key:list(value) for key,value in colors.items()}})
    if colors[selected]!=palette()["selected"] or colors[other]!=palette()["surface"]:
        raise RuntimeError("Selected Settings subtab was not visually distinct from an inactive subtab")

def choose_public_option(label, index):
    point=public_words_position(label)
    if not point:raise RuntimeError("Appearance selection label was not visible: "+label)
    desktop.click(point[0]+35,point[1]+40)
    desktop.key("Home")
    for _ in range(index):desktop.key("Down")
    desktop.key("Return")
    desktop.park_pointer()
    time.sleep(.3)

def unlock_with_enter(secret):
    stage("Unlock via Enter on public page and private password input")
    visible=text()
    if "Unlock local wallet" not in visible or "Retry storage check" in visible:
        raise RuntimeError("Locked wallet did not show the simplified Unlock page")
    desktop.focus(desktop.wait("CryptoWallet")[0])
    started=time.monotonic()
    desktop.key("Return")
    desktop.wait("Unlock local wallet",30)
    report.setdefault("unlockDialogTiming",[]).append({"visibleSeconds":round(time.monotonic()-started,3),"sameApplicationWindow":True,"sameApplicationProcess":True})
    observe_appearance("Private unlock uses persisted theme", "Unlock local wallet")
    geometry=desktop.inputs("Unlock local wallet",[secret])
    if geometry["fieldCount"]!=1 or geometry["centers"][0]+geometry["heights"][0]//2>=geometry["primary"][1]-20:
        raise RuntimeError("Private Unlock input overlapped or clipped its visible footer")
    # The input retains actual keyboard focus from Desktop.inputs. Do not click
    # the footer: this verifies the ordinary Enter form path end to end.
    desktop.key("Return")
    wait(lambda:not desktop.secret_window(),30)
    wait(lambda:account_overview_visible() and "Unlock local wallet" not in text(),30)

def appearance_campaign(installation, home, secret):
    global appearance
    stage("Verify default Light and 18 px public appearance")
    baseline=observe_appearance("Fresh default Light/18")
    click("Settings",top=True)
    click("Appearance")
    scroll_public(4,35)
    wait(lambda:"Font size" in text())
    if not re.search(r"\bLight\b",text()) or not re.search(r"\b18\s+px\b",text()):
        raise RuntimeError("Fresh Appearance controls did not default to Light and 18 px")
    assert_selected_subtab("Appearance","Wallet")
    if "Journal" in [item[11] for item in public_rows()]:
        raise RuntimeError("Removed Journal settings tab is still visible")
    stage("Change actual public font to 24 px and theme to Dark")
    choose_public_option("Font size",5)
    appearance={"theme":"light","fontSize":24}
    wait(lambda:bool(re.search(r"\b24\s+px\b",text())))
    choose_public_option("Theme",1)
    appearance={"theme":"dark","fontSize":24}
    wait(lambda:"Dark" in text())
    changed=observe_appearance("Selected Dark/24")
    if changed["brandGlyphHeight"]<baseline["brandGlyphHeight"]*1.15:
        raise RuntimeError("Increasing the selected font did not enlarge actual public text")
    preferences=home/"config/cryptowallet/ui/appearance.json"
    wait(lambda:preferences.is_file() and json.loads(preferences.read_text())==appearance)
    assert_selected_subtab("Appearance","Wallet")
    stage("Inspect actual private Bybit key/secret and visible footer at 24 px")
    click_settings_subtab("Exchange")
    wait(lambda:"Bybit connection" in text())
    assert_selected_subtab("Exchange","Wallet")
    click_primary_public("Bybit connection")
    title="Connect Bybit — enter your API key and matching API secret"
    desktop.wait(title,30)
    observe_appearance("Private Bybit uses selected theme",title)
    geometry=desktop.inputs(title,[bybit_key,bybit_secret])
    if geometry["fieldCount"]!=2 or geometry["window"][1]>850 or min(geometry["heights"])<45 or max(geometry["heights"])-min(geometry["heights"])>1 or geometry["centers"][-1]+geometry["heights"][-1]//2>=geometry["primary"][1]-20:
        raise RuntimeError("Actual Bybit API secret field or action footer was clipped at 24 px")
    desktop.accept(title)
    desktop.wait("Approve Bybit custody and API access",30)
    observe_appearance("Private custody confirmation uses selected theme","Approve Bybit custody and API access")
    # Only reach the exact consent view. Cancelling avoids credential storage,
    # API authentication/observation and all funds-moving exchange operations.
    desktop.focus(desktop.wait("Approve Bybit custody and API access")[0])
    desktop.key("Escape")
    wait_informational_cancellation("Reading Bybit")
    passed("Actual Bybit Connect asks only masked API key/secret, keeps both fields and footer visible at 24 px, reaches exact custody confirmation without a second app password, and cancels before connecting")
    stage("Restart actual wallet and verify persisted Dark/24 before Enter unlock")
    close_gracefully()
    launch(installation,home)
    observe_appearance("Restarted locked public Dark/24")
    unlock_with_enter(secret)
    restarted=observe_appearance("Restarted unlocked public Dark/24")
    if abs(restarted["brandGlyphHeight"]-changed["brandGlyphHeight"])>1 or json.loads(preferences.read_text())!=appearance:
        raise RuntimeError("Actual restart lost the selected theme or font size")
    passed("Settings Appearance has a distinct selected subtab; Light/18 defaults change to Dark/24 in the page and in-window dialogs, survive graceful restart, and Unlock submits with Enter without Retry storage check")
    # Restore the default through the same real controls so the remainder of
    # the all-network/recovery campaign uses the candidate's initial layout.
    stage("Restore Light/18 through actual Appearance settings")
    click("Settings",top=True)
    click("Appearance")
    scroll_public(4,35)
    wait(lambda:"Font size" in text())
    choose_public_option("Theme",0)
    appearance={"theme":"light","fontSize":24}
    wait(lambda:json.loads(preferences.read_text())==appearance)
    choose_public_option("Font size",2)
    appearance={"theme":"light","fontSize":18}
    wait(lambda:json.loads(preferences.read_text())==appearance)
    wait(lambda:any(row[11]=="CryptoWallet" and int(row[9])==baseline["brandGlyphHeight"] for row in public_rows()))
    observe_appearance("Restored Light/18 through actual settings")
    exchange_tab_campaign()
    exchange_wizard_draft_campaign()
    click("Main wallet",top=True)
    click("Account 0",top=True)

def ethereum_tokens(expected_address=None):
    stage("Observe actual Ethereum native and ERC-20 balance rows")
    if expected_address is None:
        click("Account 0",top=True)
        scroll_public(4,35)
        click("Ethereum")
        wait(lambda:wallet_page_visible())
        expected_address=request_receive_copy()
        if not re.fullmatch(r"0x[0-9a-fA-F]{40}",expected_address):
            raise RuntimeError("Fresh Ethereum copy did not return a complete address")
    scroll_public(4,35)
    wait(lambda:"Assets on Ethereum" in text())
    rows=public_rows(contrast=True)
    visible=" ".join(row[11] for row in rows)
    report["ethereumAssetPublicOCR"]=[{"word":row[11],"line":row[1:5],"box":[int(row[index]) for index in (6,7,8,9)]} for row in rows if row[11].strip("·.,:") in ("Token","Balance","ETH","USDT","USDC","Unknown","Decimals","18","6")]
    asset_heading=public_words_position("Assets on Ethereum",rows)
    if not asset_heading:raise RuntimeError("Ethereum asset list heading was not visible")
    def asset_button(symbol,require_enabled=False):
        desktop.park_pointer()
        # Ordinary OCR can retain a clean glyph where contrast merges its
        # border into the glyph box; contrast recovers low-opacity disabled
        # labels. Both observations must independently pass identical bounds,
        # exact-symbol, balance and button-fill checks before any click.
        point=None
        for contrast in (False,True):
            observed,picture,bounds=public_rows(contrast=contrast,with_picture=True,with_geometry=True)
            point=evm_asset_button_target(symbol,observed,picture,bounds,asset_heading[1],require_enabled)
            if point is not None:break
        if point is None:raise RuntimeError("Exact Ethereum asset button was not identified independently of its balance: "+symbol)
        report.setdefault("ethereumAssetButtonTargets",[]).append({"symbol":symbol,"center":list(point),"requireEnabled":require_enabled,"contrastOCR":contrast})
        return point
    if not all(public_words_position(title,rows) for title in ("Token","Balance","Decimals")):raise RuntimeError("Ethereum assets did not have Token, Balance and Decimals table headers")
    for symbol,decimals in (("ETH","18"),("USDT","6"),("USDC","6")):
        _,button_y=asset_button(symbol)
        words=[row[11] for row in rows if abs(int(row[7])+int(row[9])//2-button_y)<20]
        cell_rows,cell_picture,cell_bounds=public_rows(contrast=True,with_picture=True,with_geometry=True)
        if "Unknown" not in words or not public_decimal_cell(cell_rows,cell_picture,cell_bounds,button_y,decimals):
            raise RuntimeError("Offline Ethereum asset row did not display its separate unknown balance: "+symbol)
    contract="0xdAC17F958D2ee523a2206206994597C13D831ec7"
    if contract.lower() in re.sub(r"\s+","",visible).lower():raise RuntimeError("Token contract is permanently visible instead of hover-only")
    point=asset_button("USDT",require_enabled=True)
    mod.T.XTestFakeMotionEvent(desktop.d,-1,*point,0);mod.X.XFlush(desktop.d)
    captured=verify_evm_public_contract(point,contract,time.monotonic()+15)
    desktop.park_pointer()
    if not captured:raise RuntimeError("Exact full USDT contract was not readable in its actual public hover tooltip")
    crop,box,bounds=captured
    _,after_picture,after_bounds=public_rows(with_picture=True,with_geometry=True)
    if after_bounds!=bounds:raise RuntimeError("Public wallet geometry changed during hover verification")
    after_crop=after_picture.crop(box).convert("L")
    data=io.BytesIO();ImageOps.expand(after_crop.resize((after_crop.width*3,after_crop.height*3),Image.Resampling.LANCZOS),border=12,fill=255).save(data,format="PNG")
    after_raw=subprocess.check_output(["tesseract","stdin","stdout","--psm","11"],input=data.getvalue(),stderr=subprocess.DEVNULL,timeout=15)
    if after_crop.tobytes()==crop.tobytes() or exact_evm_contract_text(after_raw,contract):raise RuntimeError("Token contract tooltip remained visible after the pointer left")
    report["ethereumAssetHover"]={"exactContract":True,"contractHiddenBeforeHover":True,"dismissedAfterPointerLeave":True,"tokenTableColumns":["Token","Balance","Decimals"]}
    passed("Actual Ethereum table shows separate ETH/USDT/USDC balances and 18/6/6 decimals, with the exact token contract visible only on hover")
    stage("Select USDT and inspect its ordinary Send presentation")
    desktop.click(*asset_button("USDT",require_enabled=True))
    time.sleep(.3)
    scroll_public(4,35)
    stage("Verify selected Ethereum USDT heading before opening Send")
    wait(lambda:bool(re.search(r"Ethereum\s+[^\w]*USDT\b",text())))
    click("Send")
    stage("Verify whole-USDT units in its ordinary Send form")
    wait(lambda:bool(re.search(r"Amount.*1 means 1 USDT",text())))
    if desktop.secret_window() or "Prepared payment" in text():
        raise RuntimeError("Token selection or opening Send requested authority or prepared a payment")
    stage("Verify Max is beside the Amount textbox with aligned bottom edges")
    amount_position=public_words_position("Amount")
    if not amount_position:raise RuntimeError("Public Amount label was not observed")
    desktop.click(amount_position[0],amount_position[1]+40)
    desktop.type("1.25")
    # Blurring through the public noninteractive heading removes the caret;
    # pointer parking alone leaves it adjacent to the final decimal glyph.
    heading_position=public_words_position("Send USDT")
    if not heading_position:raise RuntimeError("Public Send USDT heading was not observed before amount inspection")
    desktop.click(*heading_position)
    desktop.park_pointer()
    time.sleep(.2)
    geometry_errors=[]
    for contrast in (False,True):
        amount_rows,amount_picture,amount_bounds=public_rows(contrast=contrast,with_picture=True,with_geometry=True)
        labels={word:[row for row in amount_rows if row[11]==word] for word in ("Amount","1.25","Max")}
        report.setdefault("sendAmountGeometryObservations",[]).append({"contrastOCR":contrast,"labels":{word:{"count":len(found),"boxes":[[int(row[index]) for index in (6,7,8,9)] for row in found]} for word,found in labels.items()}})
        try:
            report["sendAmountGeometry"]=send_amount_geometry(amount_rows,amount_picture,amount_bounds)
            break
        except RuntimeError as error:
            geometry_errors.append(str(error))
    else:raise RuntimeError("Amount/Max outlines could not be verified: "+"; ".join(geometry_errors))
    # Recipient is empty: the complete measured Max control must have its
    # disabled fill. A click on that observed disabled label must stay inert;
    # no synthetic error, quote or confirmation is needed to demonstrate it.
    stage("Check disabled Max requires a valid recipient without approval or invented amount")
    report["disabledMaxFreshGeometry"]=click_disabled_max()
    if desktop.secret_window() or "Prepared payment" in text():
        raise RuntimeError("Disabled blank-recipient Max requested authority or prepared a payment")
    report["maxRecipientGuard"]={"asset":"USDT","requiresRecipient":True,"disabledUntilValidRecipient":True,"preparedOrSent":False}
    desktop.click(amount_position[0],amount_position[1]+40)
    desktop.key("a",ctrl=True);desktop.key("BackSpace")
    desktop.click(*heading_position);desktop.park_pointer();time.sleep(.15)
    if request_receive_copy()!=expected_address:
        raise RuntimeError("USDT selection replaced the owned Ethereum receive address")
    click("Send")
    wait(lambda:"Recipient address" not in text())
    # The token form changes layout above the list. Re-find the list before
    # switching back; no stored coordinates survive a state transition.
    scroll_public(4,35)
    heading=scroll_to_public_words("Assets on Ethereum")
    asset_heading=heading
    desktop.click(*asset_button("ETH",require_enabled=True))
    time.sleep(.3)
    scroll_public(4,35)
    if desktop.secret_window() or "Prepared payment" in text() or "Recipient address" in text():
        raise RuntimeError("Returning to ETH retained token-send authority or an open form")
    report["ethereumTokenPresentation"]={"network":"ethereum-mainnet","assets":["ETH","USDT","USDC"],"decimals":[18,6,6],"tokenContract":contract,"receiveAddressSHA256":hashlib.sha256(expected_address.encode()).hexdigest(),"balanceObservation":"Unknown: no RPC service in owned network namespace","preparedOrSent":False}
    passed("Explicit USDT selection uses whole-token Send units, compact Max requires a recipient without approval, and the same owned receive address remains unchanged")
    address_book_campaign()

def public_status_contains(message):
    rows,picture,bounds=public_rows(ocr_scale=1,with_picture=True,with_geometry=True)
    x,y,w,h=bounds
    if x<0 or y<0 or x+w>picture.width or y+h>picture.height or w<60 or h<40:
        raise RuntimeError("Status feedback capture exceeds owned public bounds")
    footer=" ".join(row[11] for row in rows if int(row[7])>=y+h-31 and x+30<=int(row[6])<x+w)
    if message in footer:return True
    crop=picture.crop((x+30,y+h-30,x+w-12,y+h-1)).convert("L")
    if appearance["theme"]=="dark":crop=ImageOps.invert(crop)
    for scale in (1,2):
        data=io.BytesIO();ImageOps.expand(crop.resize((crop.width*scale,crop.height*scale),Image.Resampling.LANCZOS),border=12,fill=255).save(data,format="PNG")
        raw=subprocess.check_output(["tesseract","stdin","stdout","--psm","7"],input=data.getvalue(),stderr=subprocess.DEVNULL,timeout=10)
        if message in " ".join(raw.decode().split()):return True
    return False

def address_book_use_matches(rows):
    matches=[]
    for index,row in enumerate(rows[:-1]):
        second=rows[index+1]
        if row[11]=="Use" and second[11]=="address" and row[1:5]==second[1:5]:
            matches.append(((int(row[6])+int(second[6])+int(second[8]))//2,int(row[7])+int(row[9])//2))
    return matches

def address_book_use_position():
    for scale in (1,2):
        matches=address_book_use_matches(public_rows(ocr_scale=scale))
        if len(matches)>1:raise RuntimeError("Disposable address book unexpectedly contains multiple selectable saved rows")
        if matches:return matches[0]
    return None

def address_book_composer_cleared():
    rows,picture,bounds=public_rows(ocr_scale=1,with_picture=True,with_geometry=True)
    names=[row for row in rows if row[11]=="Name"]
    if len(names)!=1:return False
    label=names[0];left=int(label[6])+12;center=int(label[7])+int(label[9])//2
    box=(left,center+25,left+400,center+55)
    x,y,w,h=bounds
    if box[0]<x or box[1]<y or box[2]>x+w or box[3]>y+h:raise RuntimeError("Address-book composer check exceeds owned public bounds")
    # This read-only interior excludes borders and covers the entire public
    # Disposable recipient name. Save must visibly clear its freshly filled
    # composer; an earlier identical status message alone cannot pass.
    colors=picture.crop(box).getcolors(maxcolors=1)
    return colors==[(400*30,palette()["input"])]

def address_book_recipient_loaded(recipient):
    rows=public_rows(ocr_scale=1)
    label=public_words_position("Recipient address",rows)
    # Compare the complete observed input token below its own label,
    # excluding a receive address, longer identity or repaired glyph.
    return bool(label) and any(row[11]==recipient and label[1]+20<int(row[7])<label[1]+65 for row in rows)

def address_book_campaign():
    stage("Save and load a disposable Ethereum recipient through its address-book icons")
    recipient="0x"+"2"*40
    def field(label,value):
        lines={}
        for row in public_rows():lines.setdefault(tuple(row[1:5]),[]).append(row)
        positions=[position for line in lines.values() if len(line)==len(label.split()) and (position:=public_words_position(label,line))]
        if len(positions)!=1:raise RuntimeError("Address-book input label was not uniquely visible")
        position=positions[0]
        desktop.click(position[0],position[1]+40)
        desktop.key("a",ctrl=True)
        if value:desktop.type(value)
        else:desktop.key("BackSpace")
        time.sleep(.25)
    stage("Address book: open ordinary Send and fill disposable recipient")
    click("Send")
    wait(lambda:"Recipient address" in text())
    field("Recipient address",recipient)
    # Real keyboard focus visits input, Load icon, then Save icon. These are
    # the ordinary accessible controls, with no bridge or clipboard injection.
    desktop.key("Tab");desktop.key("Tab");desktop.key("Return")
    stage("Address book: inspect scoped form after keyboard Save icon activation")
    wait(lambda:"Save address" in text() and "Wallet / network" in text())
    field("Name","Disposable recipient")
    if address_book_composer_cleared():raise RuntimeError("Initial Save did not first fill its fresh composer")
    click("Save address")
    report["addressBookSaveFeedback"]={"initialObservedImmediately":"Address saved." in text()}
    stage("Address book: inspect freshly cleared composer and unique durable saved entry")
    use=wait(lambda:address_book_composer_cleared() and "Disposable recipient" in text() and address_book_use_position())
    stage("Address book: repeat the identical create without duplicating its durable recipient")
    field("Name","Disposable recipient");field("Address",recipient)
    if address_book_composer_cleared():raise RuntimeError("Identical Save retry did not first fill its fresh composer")
    click("Save address")
    report["addressBookSaveFeedback"]["repeatObservedImmediately"]="Address saved." in text()
    wait(lambda:address_book_composer_cleared() and "Disposable recipient" in text() and address_book_use_position())
    for kind,name,address,feedback,code in (
        ("invalid-address","Invalid recipient","invalid-ethereum-address","Enter a valid address for the selected network.","ADDRESS_BOOK_INVALID_ADDRESS"),
        ("duplicate-name","Disposable recipient","0x"+"3"*40,"A contact already uses this name in this wallet.","ADDRESS_BOOK_DUPLICATE_NAME"),
        ("duplicate-recipient","Another recipient",recipient,"This address and comment are already saved in this wallet.","ADDRESS_BOOK_DUPLICATE_RECIPIENT"),
    ):
        stage("Address book: reject "+kind+" with actionable feedback and retain the usable saved recipient")
        field("Name",name);field("Address",address)
        click("Save address")
        acknowledge_error((code,),"Saving encrypted address book",(feedback,))
        visible=text()
        if "Address book unavailable" in visible or "Disposable recipient" not in visible or not address_book_use_position():
            raise RuntimeError("Rejected address-book edit discarded its known saved row or showed a false storage failure")
    use=wait(address_book_use_position)
    desktop.click(*use);time.sleep(.25)
    stage("Address book: inspect saved recipient after Use address")
    wait(lambda:address_book_recipient_loaded(recipient))
    field("Recipient address","")
    desktop.key("Tab");desktop.key("Return")
    stage("Address book: inspect scoped entries after keyboard Load icon activation")
    use=wait(lambda:"Wallet / network" in text() and address_book_use_position())
    desktop.click(*use);time.sleep(.25)
    stage("Address book: inspect loaded recipient after Use address")
    wait(lambda:address_book_recipient_loaded(recipient))
    if desktop.secret_window() or "Prepared payment" in text():raise RuntimeError("Address-book selection requested authority or prepared a payment")
    click("Send")
    wait(lambda:"Recipient address" not in text())
    report["addressBook"]={"saved":True,"loaded":True,"identicalCreateRetry":True,"singleObservedSavedRowAfterRetry":True,"retryComposerCleared":True,"rejectFeedback":["invalid-address","duplicate-name","duplicate-recipient"],"savedRowUsableAfterReject":True,"network":"ethereum-mainnet","recipientSHA256":hashlib.sha256(recipient.encode()).hexdigest(),"preparedOrSent":False}
    passed("Recipient Save/Load icons persist and restore a scoped entry, identical Save retries succeed, and invalid/duplicate edits retain usable saved contacts with actionable feedback and no payment authority")

def ton_profile_oracles():
    # These public abandon/about vectors were generated by pinned @ton/ton,
    # independently of the Go implementation and the observed clipboard.
    paths=(("fixtures.json","2fe40f49672ab3f2c434a6adb496165fa05fd0d39247607af4085aa3cb75c05e"),("subwallet42-fixtures.json","c51464f4a41effa733bdfd0c3b7764129fa6d745878386e28ceea902f4ebb265"))
    accounts=[]
    for filename,digest in paths:
        raw=(ROOT/"tests/oracles/ton"/filename).read_bytes()
        if hashlib.sha256(raw).hexdigest()!=digest:raise RuntimeError("Pinned public TON profile oracle changed")
        data=json.loads(raw)
        selected=[account for account in data["accounts"] if account["network"]=="ton-mainnet" and account["index"]==0]
        if len(selected)!=1 or not re.fullmatch(r"UQ[A-Za-z0-9_-]{46}",selected[0]["address"]):raise RuntimeError("TON public profile oracle scope is invalid")
        accounts.append(selected[0])
    if accounts[0]["publicKey"]!=accounts[1]["publicKey"] or accounts[0]["address"]==accounts[1]["address"]:raise RuntimeError("TON independent profiles lost their distinct same-key identities")
    return {"legacy0":accounts[0]["address"],"subwallet42":accounts[1]["address"]}

def ton_recovery_summary_points(rows,bounds):
    # OCR locates only static public labels. Exact network/index/profile and
    # SDK address bytes are checked through fresh ordinary native selections,
    # never through repaired OCR glyphs or expected-value geometry.
    lines={}
    for row in rows:lines.setdefault(tuple(row[1:5]),[]).append(row)
    points={};x,y,w,h=bounds
    for label in ("Network","Index","Recovery profile","Receiving address"):
        wanted=(label+":").split()
        candidates=[line for line in lines.values() if len(line)>len(wanted) and [row[11] for row in line[:len(wanted)]]==wanted]
        if len(candidates)!=1:raise RuntimeError("TON public confirmation metadata label was not unique: "+label)
        line=candidates[0]
        if any(not (0<=int(row[6]) and int(row[6])+int(row[8])<w and 0<=int(row[7]) and int(row[7])+int(row[9])<h-70) for row in line):raise RuntimeError("TON public confirmation metadata escaped its owned body")
        row=line[0]
        points[label]=(x+int(row[6])+int(row[8])//2,y+int(row[7])+int(row[9])//2)
    return points

def ton_recovery_copied_field_matches(value,label,expected):
    if label not in ("Network","Index","Recovery profile","Receiving address"):return False
    pattern=re.compile(re.escape(label)+r":[ \t]*(.*?)[ \t]*")
    candidates=[match.group(1) for line in value.splitlines() if (match:=pattern.fullmatch(line.strip()))]
    return candidates==[expected] and (label!="Receiving address" or ton_recovery_copied_address_matches(value,expected))

def ton_recovery_copied_address_matches(value,expected):
    # A native text selection may include the complete public preformatted
    # summary. Only one exact Receiving-address line and one complete TON
    # identity are admitted; no OCR glyph repair or substring matching.
    candidates=[]
    for line in value.splitlines():
        match=re.fullmatch(r"Receiving address:[ \t]*(UQ[A-Za-z0-9_-]{46})[ \t]*",line.strip())
        if match:candidates.append(match.group(1))
    observed=re.findall(r"(?<![A-Za-z0-9_-])UQ[A-Za-z0-9_-]{46}(?![A-Za-z0-9_-])",value)
    return candidates==[expected] and observed==[expected]

def confirm_ton_recovery(prefix,expected):
    if prefix not in ("Add exact TON recovery profile","Recover existing TON profile"):raise RuntimeError("Unexpected TON recovery confirmation")
    window,_=desktop.wait(prefix,30)
    bounds=desktop.prompt_geometry(prefix)
    rows=private_rows(prefix)
    points=ton_recovery_summary_points(rows,bounds)
    compact=re.sub(r"\s+",""," ".join(row[11] for row in rows))
    exact_prefix="Network:ton-mainnetIndex:0Recoveryprofile:ton-bip39-slip10-v5r1-v1Receivingaddress:"
    metadata={"title":prefix,"ocrIdentityPrefixExact":compact.count(exact_prefix)==1,"nativeFieldsExact":{}}
    report.setdefault("tonRecoveryConfirmationMetadata",[]).append(metadata)
    for label,value in (("Network","ton-mainnet"),("Index","0"),("Recovery profile","ton-bip39-slip10-v5r1-v1"),("Receiving address",expected)):
        sentinel=reset_public_clipboard()
        desktop.focus(window)
        if desktop.prompt_geometry(prefix)!=bounds:raise RuntimeError("TON recovery dialog moved before public text selection")
        # Triple-click selects a public preformatted line or its whole public
        # summary. No input or recovery-phrase dialog is admitted on this route.
        for _ in range(3):desktop.click(*points[label])
        native_copy_shortcut("Ctrl+C")
        observed=wait(lambda:(copied if (copied:=clipboard())!=sentinel else None),10)
        metadata["nativeFieldsExact"][label]=ton_recovery_copied_field_matches(observed,label,value)
        if not metadata["nativeFieldsExact"][label]:raise RuntimeError("TON recovery confirmation native public metadata did not match the selected "+label)
    desktop.accept(prefix)
    wait(lambda:not desktop.secret_window(),30)

def ton_wallet_tab_count():
    _,y,_,_=desktop.geometry(desktop.wait("CryptoWallet")[0])
    low,high=public_tab_bands()["wallet"]
    return sum(row[11]=="GRAM" and y+low<int(row[7])<y+high for row in public_rows())

def ton_contract_page():
    oracle=ton_profile_oracles()
    stage("Open actual TON wallet and observe unavailable contract status")
    click("Account 0",top=True)
    scroll_public(4,35)
    click("TON")
    wait(lambda:wallet_page_visible() and "Contract status" in text())
    wait(lambda:re.search(r"Contract status[: ]+unavailable",text(),re.I),30)
    visible=text()
    if not re.search(r"\bGRAM\b",visible):
        raise RuntimeError("TON wallet still displays the retired native currency ticker")
    if "Deploy Wallet" in visible or "Review and deploy" in visible:
        raise RuntimeError("Offline TON observation enabled deployment without verified funding")
    if desktop.secret_window():
        raise RuntimeError("Read-only TON contract observation requested private approval")
    if request_receive_copy()!=oracle["subwallet42"]:raise RuntimeError("Initial TON wallet differed from its independent subwallet42 fixture")
    if ton_wallet_tab_count()!=1:raise RuntimeError("Initial TON-only workflow did not have exactly one owned wallet tab")
    passed("Actual offline TON wallet keeps contract state unavailable and exposes no deployment authority without verified funding")
    stage("Refresh actual TON contract state without an approval")
    click("Refresh contract status")
    wait(lambda:re.search(r"Contract status[: ]+unavailable",text(),re.I),30)
    if desktop.secret_window() or "Prepared TON deployment" in text():
        raise RuntimeError("TON status refresh prepared a transaction or opened an approval")
    passed("Explicit TON status refresh returns an honest provider failure without a private approval or prepared operation")
    click("Send")
    wait(lambda:"Recipient address" in text())
    if "1 means 1 GRAM" not in text():
        raise RuntimeError("TON send form did not use whole GRAM units")
    click("Send")
    wait(lambda:"Recipient address" not in text())
    stage("Inspect explicit TON recovery profile and account index controls")
    click("Settings",top=True)
    click_settings_subtab("Wallet")
    scroll_to_public_words("TON recovery profiles")
    scroll_to_public_words("Add / recover TON profile")
    visible=text()
    if "Subwallet 42" not in visible or "TON account index" not in visible:
        raise RuntimeError("TON explicit recovery profile/index controls missing")
    if "different receive address" not in visible:
        scroll_public(5,2)
        if "different receive address" not in text():
            raise RuntimeError("TON profile selector omitted changed-address recovery guidance")
    report["tonContractState"]={"actualRPCUnavailable":True,"deploymentWithoutVerifiedFunding":False,"readonlyRefreshApproval":False,"explicitRecoveryProfileAndIndex":True,"network":"ton-mainnet","fabricatedResponse":False}
    passed("Actual Settings exposes separate TON contract recovery profiles and explains that selecting another subwallet creates a different receive address")
    for attempt,title in enumerate(("Add exact TON recovery profile","Recover existing TON profile")):
        stage("Recover exact original TON subwallet0/index0" if attempt==0 else "Recover the already stored original TON profile without duplication")
        if attempt:
            click("Settings",top=True);click_settings_subtab("Wallet")
        scroll_to_public_words("TON account index")
        point=public_words_position("TON account index")
        if not point:raise RuntimeError("TON account-index control was not visible")
        desktop.click(point[0]+25,point[1]+40);desktop.key("a",ctrl=True);desktop.type("0");desktop.key("Tab")
        choose_public_option("Wallet V5R1 profile",1)
        wait(lambda:"Original subwallet 0" in text())
        scroll_to_public_words("Add / recover TON profile")
        click("Add / recover TON profile")
        confirm_ton_recovery(title,oracle["legacy0"])
        wait(lambda:wallet_page_visible() and "Contract status" in text(),30)
        # Settings can leave the ordinary workspace scrolled when the new
        # profile tab opens. Reveal its actual complete address/copy row with
        # normal wheel input, then independently remeasure and copy it.
        scroll_public(4,35)
        if request_receive_copy()!=oracle["legacy0"]:raise RuntimeError("TON recovery left the previous subwallet42 selected or changed the recovered identity")
        if ton_wallet_tab_count()!=2:raise RuntimeError("TON profile recovery duplicated or lost a wallet tab")
        if "selected TON profile could not be opened" in text():raise RuntimeError("TON recovery returned a failure after its confirmation")
    report["tonProfileRecovery"]={"network":"ton-mainnet","index":0,"selectedWalletID":0,"initialWalletID":42,"confirmationAddressMatchesIndependentSDK":True,"openedAddressMatchesIndependentSDK":True,"existingProfileConfirmed":True,"walletTabsAfterCreate":2,"walletTabsAfterRepeat":2,"freshNativeClipboardObservations":True,"fabricatedRPC":False,"preparedOrSent":False}
    passed("Actual TON recovery confirms the exact SDK-oracle subwallet0 address, opens its wallet automatically and reopens the stored identity without duplicate tabs")

def staking_return_observation(target):
    # Preserve the original predicate's short circuit and OCR call count.
    # Only fixed public booleans are retained; no pixels, OCR text or addresses.
    if target not in ("wallet","overview"):raise RuntimeError("Unexpected staking return observation")
    rows=public_rows()
    primary=wallet_page_visible(rows) if target=="wallet" else account_overview_visible(rows)
    secondary=("Send" if target=="wallet" else "Ethereum") in text() if primary else False
    samples=report.setdefault("stakingReturn",{}).setdefault(target+"Samples",[])
    if len(samples)<64:
        samples.append({"walletPage" if target=="wallet" else "overview":primary,
                        "send" if target=="wallet" else "ethereum":secondary,
                        "nearState":near_navigation_state(rows)})
    save()
    return primary and secondary

def staking_page():
    stage("Open actual NEAR wallet Staking page")
    click("Account 0",top=True)
    scroll_public(4,35)
    wait(account_overview_visible)
    stage("Select NEAR wallet row before staking")
    wait_near_navigation("wallet")
    scroll_public(4,35)
    stage("Select NEAR inner Staking tab and verify complete validator contract")
    wait_near_navigation("staking")
    if desktop.secret_window():raise RuntimeError("Opening staking unexpectedly requested private approval")
    report["stakingValidator"]="astro-stakers.poolv1.near"
    passed("Actual NEAR inner Staking tab displays AstroStakers and its complete mainnet contract without a private prompt")
    stage("Verify unqueried staking remains unknown and actual offline query fails honestly")
    scroll_to_public_words("Staked")
    visible=text()
    if not re.search(r"Staked[: ]+Unknown",visible,re.I):raise RuntimeError("Unqueried staking amount was not shown as unknown")
    scroll_public(4,35)
    scroll_to_public_words("Refresh staking state")
    click("Refresh staking state")
    deadline=time.monotonic()+45
    while time.monotonic()<deadline:
        if desktop.dialog_title("Operation failed"):
            acknowledge_error(("NETWORK_UNAVAILABLE",),"Reading staking pool account state",("could not be reached",))
        if desktop.secret_window():raise RuntimeError("Read-only staking refresh opened a private approval")
        visible=text()
        if "state is unavailable" in visible:break
        scroll_public(5,2)
        time.sleep(.15)
    else:raise RuntimeError("Actual offline staking query did not show unavailable state")
    if "No pool balance" not in visible:raise RuntimeError("Failed real staking query did not disclaim verified pool balance")
    scroll_public(4,35)
    scroll_to_public_words("Staked")
    if not re.search(r"Staked[: ]+Unknown",text(),re.I):raise RuntimeError("Failed real staking query invented a staked balance")
    passed("Actual RPC request with no service available leaves pool balance unknown and reports unavailable instead of mocked success or zero")
    stage("Verify staking whole-NEAR amount and disabled unknown-state withdrawal")
    withdraw=scroll_to_public_words("Withdraw all",contrast=True)
    visible=text()
    if "1 means 1 NEAR" not in visible:raise RuntimeError("Staking form omitted whole-NEAR amount units")
    rows=public_rows(contrast=True)
    stake=public_words_position("Stake",rows)
    withdraw=public_words_position("Withdraw all",rows)
    if not stake or not withdraw:raise RuntimeError("Staking action row could not be located independently")
    # Assert the actual rendered disabled style, independently of application
    # DOM/bridge state. Then attempt only the disabled unknown-state control;
    # an enabled preparation/confirmation button is never clicked in this drill.
    desktop.grab_server()
    try:
        mod.X.XSync(desktop.d,0)
        if desktop.secret_window():raise PrivateWindowVisible("Refusing staking public pixels while a private prompt is visible")
        picture=desktop.image().convert("RGB")
    finally:
        desktop.ungrab_server()
    def background(point):
        x,y=point
        return Counter(picture.getpixel((x+dx,y+dy)) for dx in range(-8,9) for dy in range(11,15)).most_common(1)[0][0]
    enabled,disabled=background(stake),background(withdraw)
    expected_enabled,expected_disabled=palette()["button"],palette()["disabled"]
    if max(abs(a-b) for a,b in zip(enabled,expected_enabled))>2 or max(abs(a-b) for a,b in zip(disabled,expected_disabled))>2:
        report["stakingButtonBackgroundRGB"]={"stake":list(enabled),"withdraw":list(disabled)}
        raise RuntimeError("Actual staking Withdraw did not have the disabled appearance while pool state was unknown")
    report["stakingButtonBackgroundRGB"]={"stake":list(enabled),"withdraw":list(disabled)}
    desktop.click(*withdraw)
    time.sleep(.6)
    if desktop.secret_window():raise RuntimeError("Unknown-state Withdraw opened a private approval")
    if "Prepared staking operation" in text():raise RuntimeError("Unknown-state Withdraw prepared a transaction")
    passed("Actual staking form uses whole NEAR and its disabled Withdraw remains inert when pool state is unknown")
    stage("Return from staking to ordinary NEAR Wallet and all-network table")
    scroll_public(4,35)
    sections=near_section_targets(public_rows())
    if not sections:raise RuntimeError("NEAR section navigation was not uniquely visible before returning to Wallet")
    report.setdefault("stakingReturn",{})["requestedWalletPoint"]=list(sections["Wallet"])
    desktop.click(*sections["Wallet"]);desktop.park_pointer()
    stage("Return from staking: verify ordinary NEAR Wallet")
    wait(lambda:staking_return_observation("wallet"))
    if "Validator:" in text():raise RuntimeError("Wallet section retained staking controls")
    click("Account 0",top=True)
    scroll_public(4,35)
    stage("Return from staking: verify all-network overview")
    wait(lambda:staking_return_observation("overview"))
    passed("Returning from Staking restores the ordinary NEAR Wallet and all-network overview without preparing or approving a transaction")

save()
try:
    binary = args.binary.resolve()
    if not binary.is_file():
        raise RuntimeError("Build the Wails Go executable first")
    probe = subprocess.run(["unshare", "--user", "--map-current-user", "--keep-caps", "--net", "--mount", "/bin/sh", "-c", "mount --make-rprivate / && id -u"], capture_output=True, text=True, timeout=10)
    if probe.returncode or probe.stdout.strip() == "0":
        raise RuntimeError("Private network namespace preserving ordinary UID unavailable")
    report["artifact"] = {"version": subprocess.check_output([str(binary), "--version"], text=True, timeout=10).strip(), "sha256": hashlib.sha256(binary.read_bytes()).hexdigest(), "runtime": subprocess.check_output([str(binary), "--runtime-info"], text=True, timeout=10).strip()}
    if report["artifact"]["runtime"] != "wails-webkitgtk4.1; portable-go; sandbox=none":
        raise RuntimeError("Acceptance candidate is not the sandbox-free Wails Go app")
    server = shutil.which("Xvfb") or str(ROOT / ".tools/xvfb/root/usr/bin/Xvfb")
    display = next((f":{n}" for n in range(180,190) if not pathlib.Path(f"/tmp/.X11-unix/X{n}").exists() and not pathlib.Path(f"/tmp/.X{n}-lock").exists()), None)
    if display is None:
        raise RuntimeError("No unused private test display")
    base_environment = dict(os.environ, DISPLAY=display, GDK_BACKEND="x11")
    for name in ("WAYLAND_DISPLAY", "XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS"):
        base_environment.pop(name, None)
    for name in ("HTTP_PROXY","HTTPS_PROXY","ALL_PROXY","http_proxy","https_proxy","all_proxy"):
        base_environment.pop(name,None)
    if ".tools/xvfb" in server:
        base_environment["LD_LIBRARY_PATH"] = str(ROOT / ".tools/xvfb/root/usr/lib/x86_64-linux-gnu")
    os.environ.update(DISPLAY=display, GDK_BACKEND="x11")
    with tempfile.TemporaryDirectory(prefix="cryptowallet-native-acceptance-") as temporary, tempfile.TemporaryFile() as display_log:
        folder = pathlib.Path(temporary)
        hosts_fixture=folder/"hosts"
        hosts_fixture.write_text("127.0.0.1 localhost\n::1 localhost\n127.0.0.1 ethereum-rpc.publicnode.com rpc.hyperliquid.xyz base-rpc.publicnode.com base-sepolia-rpc.publicnode.com arb1.arbitrum.io sepolia-rollup.arbitrum.io api.hyperliquid.xyz rpc.mainnet.fastnear.com rpc.testnet.fastnear.com archival-rpc.mainnet.fastnear.com archival-rpc.testnet.fastnear.com api.mainnet.aptoslabs.com toncenter.com ton.access.orbs.network\n")
        hosts_fixture.chmod(0o600)
        report["networkIsolation"]="Owned user/mount/network namespace; pinned public RPC hostnames resolve to the unreachable test-only loopback; no RPC service, mocked response or host /etc modification; namespace capabilities dropped before wallet exec."
        installations = [folder / "machine-a/app", folder / "machine-b/app"]
        for install in installations:
            install.mkdir(parents=True)
            shutil.copy2(binary, install / "cryptowallet")
            if sorted(p.name for p in install.iterdir()) != ["cryptowallet"]:
                raise RuntimeError("Portable installation contains a runtime/helper")
        xvfb = subprocess.Popen([server, display, "-screen", "0", "1600x1100x24", "-nolisten", "tcp"], env=base_environment, stdout=display_log, stderr=display_log)
        wait(lambda: pathlib.Path("/tmp/.X11-unix/X"+display[1:]).exists(), 10)
        desktop = Desktop(display.encode())
        if args.quick_import or args.staking_only or args.tokens_only or args.near_tokens_only or args.ton_only or args.history_layout_only or args.arbitrum_copy_only or args.appearance_only or args.exchange_only or args.automatic_swap_only or args.near_intents_only or args.main_row_copy_only or args.recovery_layout_only or args.clipboard_only or args.account_layout_only or args.recovery_errors_only:
            recorded=b" ".join([b"abandon"]*23+[b"art"]) if args.recovery_layout_only else b"abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about"
            home=folder/"machine-a/home"
            launch(installations[0],home)
            observe_appearance("Fresh isolated profile default Light/18")
            click("Restore from recovery phrase")
            desktop.wait("Create local wallet",30)
            desktop.inputs("Create local wallet",[different_password,different_password,recorded.decode(),""])
            desktop.accept("Create local wallet")
            desktop.wait("Imported account recovery limits",30)
            desktop.accept("Imported account recovery limits")
            wait(lambda:not desktop.secret_window())
            show_account_zero_overview()
            if args.recovery_layout_only:
                overview_layout()
                click("Settings",top=True)
                verify_storage_location(home)
                backup_phrase(recorded,different_password)
            if args.staking_only:
                staking_page()
            if args.tokens_only:
                ethereum_tokens()
            if args.near_tokens_only:
                near_tokens()
            if args.ton_only:
                ton_contract_page()
            if args.history_layout_only:
                history_layout_campaign()
            if args.arbitrum_copy_only:
                for _ in range(3):
                    addresses(("Arbitrum",))
                passed("Three repeated actual Arbitrum direct copies completed with fresh native clipboard acknowledgments")
            if args.appearance_only:
                appearance_campaign(installations[0],home,different_password)
            if args.exchange_only:
                exchange_input_campaign()
            if args.automatic_swap_only:
                exchange_automatic_swap_focused_campaign()
            if args.near_intents_only:
                near_intents_campaign(different_password)
            if args.main_row_copy_only:
                observed=main_row_copy("0x9858EfFD232B4033E47d90003D41EC34EcaEda94")
                receive_qr_campaign(observed,overview=True)
                report["mainRowCopy"]["matchesIndependentFixture"]=True
                passed("Actual main-row icon copies the exact independently derived public-fixture Ethereum address")
            if args.account_layout_only:
                account_layout_campaign(different_password,installations[0],home)
            if args.recovery_errors_only:
                account_recovery_campaign(different_password,installations[0],home)
            if args.clipboard_only:
                observed=main_row_copy("0x9858EfFD232B4033E47d90003D41EC34EcaEda94")
                clipboard_campaign(observed,different_password)
            close_gracefully()
            passed("Targeted public-fixture import reaches all-wallet overview and closes successfully")
            if args.tokens_only:
                stage("Address book: reopen the existing disposable encrypted profile after graceful exit")
                launch(installations[0],home)
                unlock_with_enter(different_password)
                click("Ethereum")
                wait(lambda:wallet_page_visible())
                click("Send")
                label=wait(lambda:public_words_position("Recipient address"))
                desktop.click(label[0],label[1]+40)
                desktop.key("Tab");desktop.key("Return")
                use=wait(lambda:"Disposable recipient" in text() and "ethereum-mainnet" in text() and address_book_use_position())
                desktop.click(*use);time.sleep(.25)
                wait(lambda:address_book_recipient_loaded("0x"+"2"*40))
                if desktop.secret_window() or "Prepared payment" in text():raise RuntimeError("Restarted address-book selection requested payment authority")
                report["addressBook"]["restoredAfterRestart"]=True
                close_gracefully()
                passed("Existing disposable encrypted profile retains its saved address through actual exit/restart/Unlock and fills the exact recipient without payment approval")
            if args.quick_import:
                launch(installations[0],home)
                unlock_with_enter(different_password)
                close_gracefully()
                passed("Targeted restart starts locked, unlocks through its actual masked prompt and exits successfully")
        else:
            launch(installations[0], folder / "machine-a/home")
            observe_appearance("Fresh isolated profile default Light/18")
            click_primary_public("Create your app password")
            stage("Enter two masked creation password fields")
            desktop.wait("Create local wallet", 30)
            desktop.inputs("Create local wallet", [password,password])
            stage("Accept private creation password")
            desktop.accept("Create local wallet")
            stage("Read generated twelve-word phrase")
            recorded = record_phrase()
            wait(lambda: not desktop.secret_window(), 30)
            show_account_zero_overview()
            passed("Single Go executable generates a random phrase after masked app-password entry and verifies recorded words in dialogs inside the same main application window")
            overview_layout()
            near_intents_campaign(password)
            staking_page()
            main_row_address=main_row_copy()
            clipboard_campaign(main_row_address,password)
            expected = addresses()
            if main_row_address!=expected.get("Ethereum"):
                raise RuntimeError("Main-row copy differed from the independently opened Ethereum wallet")
            report["mainRowCopy"]["matchesOpenedWallet"]=True
            if len(expected) != 9:
                raise RuntimeError("Native account table lost network coverage")
            report["walletsCompared"] = len(expected)
            report["walletAddressesSHA256"] = hashlib.sha256(json.dumps(expected,sort_keys=True).encode()).hexdigest()
            passed("All nine supported network wallets open and copy their full verified single-line addresses")
            passed("Middle-click closes wallet tabs and returns to the main account")
            receive_qr_campaign()
            click("Send")
            wait(lambda: "Amount" in text())
            if "Scan local QR" in text():
                raise RuntimeError("Removed QR scan returned to send form")
            passed("Send stays hidden until requested and uses whole-asset Amount wording")
            click("Settings",top=True)
            verify_storage_location(folder / "machine-a/home")
            backup_phrase(recorded,password)
            appearance_campaign(installations[0],folder/"machine-a/home",password)
            close_gracefully()
            launch(installations[1], folder / "machine-b/home")
            click("Restore from recovery phrase")
            desktop.wait("Create local wallet",30)
            desktop.inputs("Create local wallet",[different_password,different_password,recorded.decode(),""])
            desktop.accept("Create local wallet")
            desktop.wait("Imported account recovery limits",30)
            desktop.accept("Imported account recovery limits")
            wait(lambda:not desktop.secret_window(),30)
            show_account_zero_overview()
            if addresses()!=expected:
                raise RuntimeError("Fresh native app restored different wallet addresses")
            passed("Fresh independent app copy restores the same nine wallets from its recorded phrase and a different local app password")
            close_gracefully()
            # Reuse the isolated home only after an actual app exit.
            launch(installations[1],folder/"machine-b/home")
            unlock_with_enter(different_password)
            passed("WebKitGTK restart begins locked and unlocks the restored encrypted profile")
            account_recovery_campaign(different_password,installations[1],folder/"machine-b/home")
            close_gracefully()
            passed("All public window closes exit successfully within ten seconds without termination or force-kill")
        for log in logs:
            log.seek(0)
            output=log.read()
            if any(value in output for value in (password.encode(),different_password.encode(),recorded,bybit_key.encode(),bybit_secret.encode())):
                raise RuntimeError("Synthetic private canary escaped to process logs")
        report["status"]="PASS"
except Exception as exc:
    # No exception payload from OCR, GTK input or subprocess transport is logged.
    report.update(status="FAIL",reason=str(exc) if isinstance(exc,RuntimeError) else "Native acceptance failed; private diagnostics withheld")
    if "desktop" in globals():
        report["ownedWindowTitles"]=[title for _,title in desktop.windows()]
        report["ownedWindowMetadata"]=desktop.window_metadata()
finally:
    stop()
    if xvfb is not None:
        xvfb.terminate()
        try: xvfb.wait(timeout=5)
        except subprocess.TimeoutExpired: xvfb.kill();xvfb.wait(timeout=5)
    for log in logs: log.close()
    recorded=None
    report["sourceStable"] = source_identity() == report["sourceSHA256"]
    if report["status"] == "PASS" and not report["sourceStable"]:
        report.update(status="FAIL", reason="Source changed during acceptance; rerun the current candidate")
    save()
    print(json.dumps(report,indent=2))
raise SystemExit(0 if report["status"]=="PASS" else 1)
