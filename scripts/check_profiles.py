"""Browser regression check: uv run --with playwright python scripts/check_profiles.py.

Build bin/streampoint.farmer-linux first. Uses an empty real backend and simulated Twitch
accounts; it never signs in or contacts Twitch. Set CHROMIUM_EXECUTABLE if needed.
"""
import asyncio
import contextlib
import json
import os
from pathlib import Path
import signal
import subprocess
import tempfile
import time

from playwright.async_api import async_playwright, expect


def check_terminal(binary):
    if os.name != "posix":
        return
    import fcntl
    import pty
    import select
    import struct
    import termios
    import time

    with tempfile.TemporaryDirectory(prefix="streampoint.farmer-terminal-") as directory:
        store = Path(directory, "streampoint.farmer", "profiles", "twitch")
        store.mkdir(parents=True)
        (store / "shared.json").write_text('{"web_port":0}')
        for user_id in range(1, 5):
            account = store / str(user_id)
            account.mkdir()
            (account / "config.json").write_text(json.dumps({"account_login": "terminaluser" + str(user_id), "auth_token": ""}))
        kick_store=Path(directory,'streampoint.farmer','profiles','kick')
        for user_id in range(1,5):
            account=kick_store/str(user_id);account.mkdir(parents=True)
            (account/'config.json').write_text(json.dumps({'id':str(user_id),'login':'terminalkick'+str(user_id),'session_token':'fixture-not-a-live-session'}))
        master, slave = pty.openpty()
        fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack("HHHH", 40, 120, 0, 0))
        process = subprocess.Popen([str(binary)], stdin=slave, stdout=slave, stderr=slave,
                                   cwd=directory, env={**os.environ, "XDG_CONFIG_HOME": directory,
                                                       "TWITCH_TOKEN": "", "TERM": "xterm-256color"})
        os.close(slave)
        output = bytearray()

        def read_until(text):
            deadline = time.monotonic() + 8
            while text not in output and time.monotonic() < deadline:
                if select.select([master], [], [], 0.1)[0]:
                    try:
                        output.extend(os.read(master, 65536))
                    except OSError:
                        break
            assert text in output, "Terminal did not display " + repr(text)

        try:
            read_until(b"U Add user")
            read_until(b"0/8 profiles running")
            read_until(b"CPU")
            os.write(master,b"4")
            read_until(b"Automation: disabled")
            os.write(master,b"0")
            time.sleep(0.2)
            for user_id in range(1, 5):
                read_until(("terminaluser" + str(user_id)).encode())
            os.write(master, b"U")
            read_until(b"Add Twitch user")
            secret = b"privateCredentialNeverEcho123456"
            os.write(master, secret)
            read_until(b"login URL entered")
            assert secret not in output, "Terminal echoed the credential"
            os.write(master, b"\x1b")
            time.sleep(0.2)
            output.clear()
            os.write(master,b"P")
            read_until(b"Kick")
            os.write(master,b"\x1b[6~")
            for user_id in range(1,5):read_until(('terminalkick'+str(user_id)).encode())
            os.write(master,b"1")
            read_until(b"Event Log")
            for user_id in range(1,5):read_until(('terminalkick'+str(user_id)).encode())
            os.write(master,b"2")
            read_until(b"Kick channel points")
            output.clear()
            os.write(master,b"1")
            read_until(b"Streams")
            os.write(master,b"U")
            read_until(b"session_token")
            kick_secret=b"anotherPrivateCredentialNeverEcho"
            os.write(master,kick_secret)
            read_until(b"login URL entered")
            assert kick_secret not in output,'Kick credential echoed'
            os.write(master,b"\x1b")
            time.sleep(0.2)
            os.write(master, b"q")
            process.wait(timeout=8)
            assert process.returncode == 0, "Terminal did not shut down cleanly"
        finally:
            if process.poll() is None:
                process.terminate()
                process.wait(timeout=8)
            os.close(master)
        print("Terminal checks passed: eight-profile overview, Twitch/Kick Channels and Help, shared Event Log, masked logins, cancel, and quit.")


async def check(base):
    async with async_playwright() as playwright:
        executable = os.getenv("CHROMIUM_EXECUTABLE")
        if not executable and not Path(playwright.chromium.executable_path).exists():
            installed = sorted((Path.home() / ".cache/ms-playwright").glob("chromium_headless_shell-*/chrome-headless-shell-linux64/chrome-headless-shell"))
            executable = str(installed[-1]) if installed else None
        browser = await playwright.chromium.launch(**({"executable_path": executable} if executable else {}))
        page = await browser.new_page(viewport={"width": 1280, "height": 900})
        errors = []
        page.on("pageerror", lambda error: errors.append(str(error)))
        await page.route("https://**/*", lambda route: route.abort())
        await page.goto(base)
        await expect(page.locator("#profile-bar")).to_be_visible()
        await expect(page.get_by_role("button", name="Add user", exact=True)).to_be_visible()
        await expect(page.locator("#profile-status")).to_contain_text("Add a twitch account")
        await page.locator("#profile-add").click()
        await page.locator("#profile-credential").fill("bad")
        await page.locator("#profile-login-save").click()
        await expect(page.locator("#profile-login-error")).to_contain_text("paste a Twitch")
        assert await page.locator("#profile-credential").input_value() == ""
        await page.locator("#profile-login-cancel").click()

        accounts = [
            {"id": "1", "login": "alice", "status": "running"},
            {"id": "2", "login": "bob", "status": "running"},
            {"id": "3", "login": "dana", "status": "running"},
            {"id": "4", "login": "erin", "status": "running"},
        ]
        delay_alice = False
        overview_delays = []
        overview_busy = False
        overview_failed = False
        bob_failed = False
        seen_shared_updates = []

        async def account_api(route):
            nonlocal delay_alice
            request = route.request
            path = request.url.removeprefix(base).replace("/api/platforms/twitch/", "/api/")
            body = {}
            status = 200
            if path == "/api/profiles":
                if request.method == "POST":
                    credential = request.post_data_json["credential"]
                    if credential.startswith("duplicate"):
                        status, body = 400, {"error": "account already exists; use Reconnect"}
                    else:
                        body = {"id": "5", "login": "charlie", "status": "running"}
                        accounts.append(body)
                        status = 201
                else:
                    body = {"profiles": accounts.copy(), "login_url": "https://id.twitch.tv/oauth2/authorize?force_verify=true"}
            elif path == "/api/profiles/overview":
                rows = []
                for account in accounts:
                    available = account["status"] == "running" and not (overview_busy and account["id"] == "4")
                    earned = 0 if account["id"] == "4" else int(account["id"]) * 100
                    rows.append({**account, "data_available": available,
                                 "earned_points": earned if available else None,
                                 "channels":[{"login":"streamer","gain":earned if available else None,"balance":(0 if account['id']=='4' else int(account['id'])*1000) if available else None,"verified_at":1795349348909 if available else None},{"login":"dropchan","gain":0,"balance":None,"verified_at":None}],
                                 "updating": overview_busy and account["id"] == "4",
                                 "streams": [{"login": "streamer", "mode": "points"},
                                             {"login": "dropchan", "mode": "both" if account["id"] == "2" else "drops"}] if available else []})
                body = {"profiles": rows, "total_profiles": len(rows),
                        "running_profiles": sum(account["status"] == "running" for account in accounts),
                        "active_streams": sum(len(row["streams"]) for row in rows),
                        "updating_profiles": sum(row["updating"] for row in rows)}
                if overview_delays:
                    await asyncio.sleep(overview_delays.pop(0))
                if overview_failed:
                    status, body = 503, {"error": "fixture temporarily unavailable"}
            else:
                parts = path.split("/")
                account_id = parts[3]
                account = next(item for item in accounts if item["id"] == account_id)
                action = "/".join(parts[4:])
                if request.method == "DELETE":
                    accounts.remove(account)
                    body = {"removed": True}
                elif request.method == "POST":
                    if action == "reconnect":
                        status, body = 409, {"error": "login belongs to another Twitch account"}
                    else:
                        account["status"] = "stopped" if action == "stop" else "running"
                        body = {"ok": True}
                elif action == "stats":
                    if account_id == "1" and delay_alice:
                        await asyncio.sleep(0.45)
                    body = {"version": "test", "user": account["login"], "user_id": account_id,
                            "uptime": "1m", "total_points": int(account_id) * 100,
                            "total_claims": int(account_id), "active_drops": 0,
                            "channels_online": 1, "channels_watching": 1, "channels_total": 1}
                    if account_id == "2" and bob_failed:
                        status, body = 503, {"error": "fixture account unavailable"}
                elif action == "channels":
                    body = [{"login": "streamer", "display_name": account["login"] + " streamer",
                             "channel_id": "100", "priority": 2, "is_online": True,
                             "is_watching": True, "game_name": "A game", "viewer_count": 10,
                             "balance": int(account_id) * 100, "earned": 0, "claims": 0}]
                elif action == "logs":
                    body = [{"time": "12:00", "message": account["login"] + " account log"}]
                else:
                    body = []
            with contextlib.suppress(Exception):  # Account switching aborts obsolete requests.
                await route.fulfill(status=status, json=body)

        await page.route(base + "/api/platforms/twitch/profiles", account_api)
        await page.route(base + "/api/platforms/twitch/profiles/**", account_api)
        await page.route(base + "/api/profiles", account_api)
        await page.route(base + "/api/profiles/**", account_api)
        policies = {}
        reward_calls = []
        reward_broken = True
        async def reward_api(route):
            nonlocal reward_broken
            path = route.request.url.removeprefix(base)
            key = path.split('/')[5]
            reward_calls.append((route.request.method, path))
            default = {"enabled":False,"preferred_type":"","max_cost":None,"daily_limit":None,"reserve":None}
            if route.request.method == 'PUT':
                policies[key] = route.request.post_data_json
            if path.endswith('/refresh'):
                reward_broken = False
            now = int(time.time()*1000)
            checks = [{"channel":"guaxilol1","state":"failed" if reward_broken else "ok","attempted_at":now,"error":"Twitch catalogue HTTP 503" if reward_broken else ""},
                      {"channel":"streamer","state":"ok","attempted_at":now},
                      {"channel":"empty","state":"ok","attempted_at":now}]
            boost = {"title":"Bônus +15% XP PokeIdle","cost":200,"minutes":60,"available":True}
            catalogues = [{"channel":"streamer","verified_at":now,"rewards":[boost]},
                          {"channel":"guaxilol1","verified_at":now-300000 if reward_broken else now,"rewards":[boost]},
                          {"channel":"empty","verified_at":now,"rewards":[]}]
            history = [{"id":"fixture-operation-01234567890123456789","channel":"streamer","type":"xp","cost":200,"state":"uncertain","at":now,"reason":"Fixture response lost; verify before resolving"}]
            await route.fulfill(json={"policy":policies.get(key,default),"spent_today":200,"checks":checks,"catalogues":catalogues,"history":history,"message":""})
        await page.route(base + '/api/platforms/twitch/profiles/*/rewards**', reward_api)
        await page.route(base + '/api/resources', lambda route: route.fulfill(json={"cpu_percent":12.5,"rss_bytes":33554432,"partial":False}))
        await page.reload()
        await expect(page.locator("#user-info")).to_have_text("alice · 1")
        await expect(page.locator('.tab.active')).to_have_attribute('data-tab','overview')
        await expect(page.locator('#log-list')).to_be_hidden()
        await expect(page.locator("#overview-summary")).to_have_text("4/4 profiles running · 8 active streams")
        await expect(page.locator("#overview-body tr[data-profile]")).to_have_count(4)
        await expect(page.locator("#overview-body .overview-stream")).to_have_count(8)
        await expect(page.locator('#overview-body tr[data-account="4"][data-channel="streamer"] .overview-gain')).to_have_text("0")
        await page.locator('#overview-body tr[data-profile="2"] button').focus()
        await page.keyboard.press("Tab")
        assert await page.locator('.tab.active').get_attribute('data-tab') == 'overview', "Overview keyboard focus switched detail tabs"
        await page.locator('#overview-body tr[data-profile="2"] button').click()
        await expect(page.locator("#user-info")).to_have_text("bob · 2")
        await expect(page.locator('#overview-body tr[data-profile="2"]')).to_have_class(__import__("re").compile(r"\bselected\b"))
        await page.locator('.tab[data-tab="drops"]').click()
        await expect(page.locator("#profile-overview")).to_be_hidden()
        await page.locator('.tab[data-tab="channels"]').click()
        await expect(page.locator("#channels-body")).to_contain_text("bob streamer")
        await expect(page.locator("#s-points")).to_have_text("200")

        # The overview updates independently of a failed selected-account request.
        bob_failed = True
        await page.locator("#profile-select").select_option("1")
        await page.locator("#profile-select").select_option("2")
        await expect(page.locator("#profile-status")).to_contain_text("Refresh failed")
        await expect(page.locator("#overview-summary")).to_have_text("4/4 profiles running · 8 active streams")
        await expect(page.locator("#overview-body .overview-stream")).to_have_count(8)
        bob_failed = False
        overview_busy = True
        await page.locator("#profile-select").select_option("1")
        await expect(page.locator('#overview-body tr[data-profile="4"]')).to_contain_text("Updating")
        await expect(page.locator('#overview-body tr[data-account="4"][data-channel="streamer"] .overview-gain')).to_have_text("—")
        await expect(page.locator("#overview-body tr[data-profile]")).to_have_count(4)
        overview_busy = False

        # A late overview response must not overwrite a newer snapshot.
        overview_delays.extend([0.45, 0])
        await page.locator("#profile-select").select_option("2")
        await page.wait_for_timeout(75)
        accounts[3]["status"] = "stopped"
        await page.locator("#profile-select").select_option("1")
        await expect(page.locator("#overview-summary")).to_have_text("3/4 profiles running · 6 active streams")
        await page.wait_for_timeout(500)
        await expect(page.locator("#overview-summary")).to_have_text("3/4 profiles running · 6 active streams")
        overview_failed = True
        await page.locator("#profile-select").select_option("2")
        await expect(page.locator("#overview-status")).to_contain_text("last snapshot retained")
        await expect(page.locator("#overview-body tr[data-profile]")).to_have_count(4)
        overview_failed = False
        accounts[3]["status"] = "running"
        await page.locator("#profile-select").select_option("1")
        await expect(page.locator("#overview-summary")).to_have_text("4/4 profiles running · 8 active streams")

        # An obsolete slow refresh must never repaint the previous account.
        delay_alice = True
        await page.locator("#profile-select").select_option("1")
        await page.wait_for_timeout(50)
        await page.locator("#profile-select").select_option("2")
        await expect(page.locator("#user-info")).to_have_text("bob · 2")
        await page.wait_for_timeout(650)
        await expect(page.locator("#user-info")).to_have_text("bob · 2")
        await expect(page.locator("#s-points")).to_have_text("200")

        await page.locator("#profile-stop").click()
        await expect(page.locator("#profile-status")).to_contain_text("bob: stopped")
        await expect(page.locator("#channels-body")).not_to_contain_text("bob streamer")
        assert accounts[0]["status"] == "running"
        await page.locator("#profile-start").click()
        await expect(page.locator("#profile-status")).to_contain_text("bob: running")

        async def record_shared(route):
            if route.request.method != "GET":
                seen_shared_updates.append(route.request.url)
            await route.continue_()
        await page.route(base + "/api/platforms/twitch/shared/**", record_shared)
        await page.locator('[data-act="pri"]').click()
        response = await page.request.get(base + "/api/shared/channels")
        # The click handler awaits persistence before showing success.
        for _ in range(30):
            channels = await response.json()
            if channels[0]["priority"] == 1:
                break
            await asyncio.sleep(0.05)
            response = await page.request.get(base + "/api/shared/channels")
        assert channels[0]["priority"] == 1
        assert seen_shared_updates and "/api/platforms/twitch/shared/channels/streamer/priority" in seen_shared_updates[-1]

        await page.locator("#profile-reconnect").click()
        await page.locator("#profile-credential").fill("a" * 30)
        for _ in range(7):
            await page.keyboard.press("Tab")
            assert await page.evaluate("!!document.activeElement.closest('#profile-login')"), "Focus escaped login dialog"
        await page.locator("#profile-login-save").click()
        await expect(page.locator("#profile-login-error")).to_contain_text("another Twitch account")
        assert accounts[1]["login"] == "bob"
        await page.locator("#profile-login-cancel").click()

        await page.locator("#profile-add").click()
        await page.locator("#profile-credential").fill("c" * 30)
        await page.locator("#profile-login-save").click()
        await expect(page.locator("#user-info")).to_have_text("charlie · 5")
        page.once("dialog", lambda dialog: dialog.accept())
        await page.locator("#profile-remove").click()
        await expect(page.locator("#profile-select option")).to_have_count(4)
        assert [account["login"] for account in accounts] == ["alice", "bob", "dana", "erin"]
        await expect(page.locator("#user-info")).to_have_text("alice · 1")
        await expect(page.locator("#channels-body")).to_contain_text("alice streamer")
        await expect(page.locator("#overview-summary")).to_have_text("4/4 profiles running · 8 active streams")
        await page.locator('.tab[data-tab="rewards"]').click()
        await expect(page.locator('#reward-policy fieldset')).to_be_enabled()
        await expect(page.locator('#reward-enabled')).not_to_be_checked()
        await expect(page.locator('#reward-catalogue')).to_contain_text('200')
        await expect(page.locator('#panel-rewards .reward-box')).to_have_count(3)
        await expect(page.locator('#reward-checks .failed')).to_contain_text('guaxilol1')
        await expect(page.locator('#reward-catalogue')).to_contain_text('Unverified (cached)')
        await expect(page.locator('#reward-catalogue')).to_contain_text('No matching PokeIdle boosts.')
        await expect(page.locator('#reward-history')).to_contain_text('uncertain')
        await expect(page.get_by_role('button',name='Verified not sent',exact=True)).to_be_visible()
        await page.screenshot(path='/tmp/streampoint-rewards-desktop.png',full_page=True)

        await expect(page.locator('#resource-usage')).to_have_text('CPU 12.5% · RAM 32.0 MiB')
        await page.locator('#reward-type').select_option('xp')
        await page.locator('#reward-max').fill('200')
        await page.locator('#reward-day').fill('600')
        await page.locator('#reward-reserve').fill('100')
        await page.locator('#reward-enabled').check()
        await page.locator('#reward-policy button[type="submit"]').click()
        await expect(page.locator('#reward-status')).to_contain_text('enabled')
        assert policies['1']['daily_limit'] == 600
        await page.locator('#reward-max').fill('250')
        await page.locator('#reward-refresh').click()
        await expect(page.locator('#reward-max')).to_have_value('250')
        await expect(page.locator('#reward-checks .failed')).to_have_count(0)
        await expect(page.locator('#reward-catalogue')).not_to_contain_text('Unverified (cached)')

        await page.locator('#profile-select').select_option('2')
        await page.locator('.tab[data-tab="rewards"]').click()
        await expect(page.locator('#reward-enabled')).not_to_be_checked()
        await expect(page.locator('#reward-max')).to_have_value('')
        await page.set_viewport_size({'width':390,'height':844})
        assert await page.evaluate('document.documentElement.scrollWidth <= innerWidth + 1')
        for table in await page.locator('#panel-rewards .table-wrap').all():
            assert await table.evaluate('element => element.scrollWidth > element.clientWidth'), 'Rewards table cannot scroll on mobile'
        await page.screenshot(path='/tmp/streampoint-rewards-mobile.png',full_page=True)
        await page.set_viewport_size({'width':1280,'height':900})
        await page.locator('.tab[data-tab="channels"]').click()
        await page.locator('#btn-add-channel').click()
        await expect(page.locator('#channel-partners option')).to_have_count(23)
        await expect(page.locator('#channel-partners option[value="patopapao"]')).to_have_count(1)
        await expect(page.locator('#channel-partners option[value="patopapao2"]')).to_have_count(0)
        await expect(page.locator('#channel-partner-status')).to_contain_text('snapshot')
        await page.locator('#channel-partners').select_option('patopapao')
        await expect(page.locator('#add-channel-input')).to_have_value('patopapao')
        await page.locator('#modal-add-channel [data-modal-close]').click()
        # Platform identity collisions, separate targets and masked Kick login.
        kick_accounts = [
            {"id":"1","login":"kickalice","status":"running","platform":"kick","channel":"kickstream","observed_gain":20,"balances":{"kickstream":{"points":0,"verifiedAt":1795349348909}},"channels":[{"login":"kickstream","is_online":True,"eligible":True,"viewer_count":50}],"log_entries":[{"time":"2026-11-22T12:09:11Z","message":"kickstream observed gain +20 (balance 20)"}]},
            {"id":"2","login":"kickbob","status":"paused","platform":"kick","channel":"","observed_gain":0,"balances":{}},
            {"id":"3","login":"kickdana","status":"waiting","platform":"kick","channel":"","observed_gain":0,"balances":{}},
            {"id":"4","login":"kickerror","status":"error","error":"Kick worker unavailable","platform":"kick","channel":"","observed_gain":0,"balances":{}},
        ]
        kick_settings = {"channels":["kickstream","unknownstream"],"pointsInterval":600,"lookupInterval":900,"noGainSeconds":1800}
        async def kick_api(route):
            path = route.request.url.removeprefix(base)
            if path.endswith('/shared/settings'):
                if route.request.method == 'PUT': kick_settings.update(route.request.post_data_json)
                await route.fulfill(json=kick_settings)
            elif route.request.method == 'POST':
                await route.fulfill(status=400,json={"error":"Kick fixture rejected session"})
            else: await route.fulfill(json={"profiles":kick_accounts})
        await page.route(base + '/api/platforms/kick/**',kick_api)
        async def combined_overview(route):
            rows = [{**account,"platform":"twitch","streams":[],"data_available":True,"earned_points":0,"channels":[{"login":"streamer","gain":0,"balance":123,"verified_at":1795349348909}]} for account in accounts]
            rows += [{**account,"streams":[{"login":"kickstream","mode":"points"}] if account['channel'] else [],"data_available":True,"earned_points":account['observed_gain'],"channels":[{"login":"kickstream","gain":20 if account['id']=='1' else 0,"balance":0 if account['id']=='1' else None,"verified_at":1795349348909 if account['id']=='1' else None},{"login":"unknownstream","gain":None,"balance":None,"verified_at":None}]} for account in kick_accounts]
            await route.fulfill(json={"profiles":rows,"total_profiles":8,"running_profiles":5,"active_streams":1,"updating_profiles":0})
        await page.route(base + '/api/profiles/overview',combined_overview)
        await page.locator('#platform-select').select_option('kick')
        await expect(page.locator('#user-info')).to_have_text('kickalice · 1')
        await expect(page.locator('#points-label')).to_have_text('Gain')
        await expect(page.locator('#s-points')).to_have_text('20')
        await expect(page.locator('#profile-select option')).to_have_count(4)
        await expect(page.locator('#overview-body tr[data-profile]')).to_have_count(8)
        await page.locator('.tab[data-tab="overview"]').click()
        await expect(page.locator('#profile-overview')).to_be_visible()
        await expect(page.locator('#log-list')).to_be_hidden()
        gain=page.locator('#overview-body tr[data-platform="kick"][data-account="1"][data-channel="kickstream"] .overview-gain')
        await expect(gain).to_have_text('20')
        await expect(page.locator('#overview-body tr[data-platform="kick"][data-account="1"][data-channel="kickstream"] .overview-balance')).to_have_text('0')
        await expect(page.locator('#overview-body tr[data-platform="kick"][data-account="1"][data-channel="unknownstream"] .overview-balance')).to_have_text('—')
        assert 'obs' not in await gain.inner_text()
        await page.screenshot(path='/tmp/streampoint-overview-desktop.png',full_page=True)
        await page.locator('#overview-body tr[data-platform="kick"][data-profile="1"] button').click()
        await expect(page.locator('#profile-overview')).to_be_hidden()
        await expect(page.locator('#tab-bar')).to_be_visible()
        await expect(page.locator('.tab[data-tab="drops"]')).to_be_hidden()
        await expect(page.locator('.tab[data-tab="claimed"]')).to_be_hidden()
        await expect(page.locator('#log-list .log-entry')).to_have_count(1)
        await expect(page.locator('#log-list .log-time')).to_have_text(__import__('re').compile(r'^\d{2}:\d{2}:\d{2}$'))
        await expect(page.locator('#log-list .log-msg.points')).to_contain_text('observed gain +20')
        await expect(page.locator('#channels-body tr[data-login="kickstream"]')).to_contain_text('ACTIVE')
        await expect(page.locator('#channels-body tr[data-login="kickstream"] td.r').last).to_have_text('0')
        await expect(page.locator('#channels-body tr[data-login="unknownstream"] td.r').last).to_have_text('—')
        # Kick watches one selected stream while retaining all configured targets.
        kick_accounts[0]['active_channels']=['thirdstream']
        kick_settings['channels'].append('thirdstream')
        await page.locator('#profile-select').select_option('2')
        await page.locator('#profile-select').select_option('1')
        await expect(page.locator('#s-watching')).to_have_text('1/1')
        await expect(page.locator('#channels-body .status-text',has_text='ACTIVE')).to_have_count(1)
        kick_accounts[0]['active_channels']=['kickstream']
        kick_settings['channels'].remove('thirdstream')
        await page.locator('#profile-select').select_option('2')
        await page.locator('#profile-select').select_option('1')
        await expect(page.locator('#s-watching')).to_have_text('1/1')
        await page.screenshot(path='/tmp/streampoint-kick-desktop.png',full_page=True)
        await page.locator('.tab[data-tab="help"]').click()
        await expect(page.locator('#kick-help')).to_be_visible()
        await expect(page.locator('#twitch-help')).to_be_hidden()
        await page.locator('.tab[data-tab="channels"]').click()
        await page.locator('#btn-add-channel').click()
        await expect(page.locator('#channel-partners option')).to_have_count(25)
        await expect(page.locator('#channel-partners option[value="patopapao2"]')).to_have_count(1)
        await expect(page.locator('#channel-partners option[value="patopapao"]')).to_have_count(0)
        await page.locator('#channel-partners').select_option('patopapao2')
        await expect(page.locator('#add-channel-input')).to_have_value('patopapao2')
        await page.locator('#add-channel-input').fill('otherstream')
        await page.locator('#btn-add-channel-confirm').click()
        await expect(page.locator('#channels-body tr[data-login="otherstream"]')).to_have_count(1)
        assert kick_settings['channels'] == ['kickstream','unknownstream','otherstream']
        assert kick_settings['pointsInterval'] == 600 and kick_settings['lookupInterval'] == 900
        page.once('dialog',lambda dialog:dialog.accept())
        await page.locator('#channels-body tr[data-login="otherstream"] button[data-act="del"]').click()
        await expect(page.locator('#channels-body tr[data-login="otherstream"]')).to_have_count(0)
        await page.set_viewport_size({'width':390,'height':844})
        await expect(page.locator('#log-list')).to_be_visible()
        assert await page.evaluate('document.documentElement.scrollWidth <= innerWidth + 1')
        await page.screenshot(path='/tmp/streampoint-kick-mobile.png',full_page=True)
        await page.set_viewport_size({'width':1280,'height':900})
        await page.locator('#profile-select').select_option('2')
        await expect(page.locator('#profile-status')).to_contain_text('paused')
        await expect(page.locator('#log-list')).to_contain_text('no events yet')
        await page.locator('#profile-select').select_option('4')
        await expect(page.locator('#profile-status')).to_contain_text('Kick worker unavailable')
        await page.locator('#profile-add').click()
        assert await page.locator('#profile-credential').get_attribute('type') == 'password'
        await page.locator('#profile-credential').fill('fake-session-not-live')
        await page.locator('#profile-login-save').click()
        await expect(page.locator('#profile-login-error')).to_contain_text('Kick fixture')
        assert await page.locator('#profile-credential').input_value() == ''
        await page.locator('#profile-login-cancel').click()
        await page.locator('.tab[data-tab="overview"]').click()
        await page.locator('#overview-body tr[data-platform="twitch"][data-profile="2"] button').click()
        await expect(page.locator('#platform-select')).to_have_value('twitch')
        await expect(page.locator('#user-info')).to_have_text('bob · 2')
        await expect(page.locator('#tab-bar')).to_be_visible()
        await page.screenshot(path="/tmp/streampoint.farmer-profiles.png", full_page=True)
        await page.set_viewport_size({"width":390, "height":844})
        await page.locator('.tab[data-tab="overview"]').click()
        await expect(page.locator("#profile-overview")).to_be_visible()
        dimensions = await page.evaluate("({page:document.documentElement.scrollWidth, viewport:innerWidth, overview:document.querySelector('#profile-overview').getBoundingClientRect().right})")
        assert dimensions["page"] <= dimensions["viewport"] + 1, "Mobile page overflow: " + repr(dimensions)
        assert await page.locator('.overview-scroll').evaluate("element => element.scrollWidth > element.clientWidth"), "Wide overview cannot scroll on mobile"
        await page.screenshot(path="/tmp/streampoint-overview-mobile.png", full_page=True)
        assert not errors, errors
        await browser.close()
        print("Browser checks passed: empty setup, credential errors, two-account selection, stale responses, shared edits, start/stop, reconnect, add/remove, dialog keyboard focus, eight-profile overview, shared Twitch/Kick logs, target edits preserving intervals, partial failures, stale overview responses, and desktop/mobile layouts.")


if __name__ == "__main__":
    binary = Path(__file__).resolve().parents[1] / "bin" / "streampoint.farmer-linux"
    check_terminal(binary)
    with tempfile.TemporaryDirectory(prefix="streampoint.farmer-browser-") as directory:
        profile_directory = Path(directory, "streampoint.farmer", "profiles", "twitch")
        profile_directory.mkdir(parents=True)
        (profile_directory / "shared.json").write_text(json.dumps({"web_bind": "127.0.0.1", "web_port": 0,
            "channel_configs": [{"id": "100", "login": "streamer", "priority": 2}]}))
        process = subprocess.Popen([str(binary), "--headless"], stdout=subprocess.PIPE,
                                   stderr=subprocess.STDOUT, text=True, cwd=directory,
                                   env={**os.environ, "XDG_CONFIG_HOME": directory, "TWITCH_TOKEN": ""})
        try:
            startup = []
            for line in process.stdout:
                startup.append(line)
                if line.startswith("Dashboard: "):
                    asyncio.run(check(line.strip().removeprefix("Dashboard: ")))
                    break
            else:
                raise RuntimeError("Dashboard did not start: " + "".join(startup))
        finally:
            process.send_signal(signal.SIGTERM)
            process.wait(timeout=30)
