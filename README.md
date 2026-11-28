# streampoint.farmer

Run Twitch and Kick accounts side by side from a terminal or local web dashboard. The **Overview** shows each account's channels, observed gain, last known balance and verification time. Channels are shared within each platform. Logins, balances, reward spending and redemption history belong to the individual account.

[Set up streampoint.farmer, add an account and configure auto-claim](docs/setup.md)

| Feature | Twitch | Kick |
| --- | --- | --- |
| Channel points | Watch-time points and automatic bonus chest claims | Watches one active channel per account from up to eight targets |
| Drops | Campaign selection, filters, automatic claiming and received history | Unavailable |
| PokeIdle boosts | Optional per-account redemption policy | Optional per-account redemption policy |

## Dashboard walkthrough

### 1. Start the dashboard

On Linux x86_64, install Go 1.26.1 or newer, stable Rust with Cargo, Make and Python 3. Run these commands from the repository root:

```sh
make build
python3 scripts/install.py
~/.local/bin/streampoint.farmer --headless
```

Open <http://127.0.0.1:8080>. Choose **Twitch** or **Kick** in the platform selector, then click **Add user**.

![Account toolbar on first launch with Twitch selected and the Add user button](docs/images/choose-platform.png)

### 2. Sign in to the selected platform

**Twitch.** Click **Open Twitch login**, authorize the intended account in your browser and paste the full returned URL into the masked field. Click **Save user**. For a second Twitch account, open the login link in a separate browser profile.

![Add Twitch user dialog with login link, masked URL field and Save user button](docs/images/twitch-login.png)

**Kick.** Sign in at kick.com, then open your browser's developer tools. Under **Application** or **Storage**, open the cookies for kick.com. Copy only the value of `session_token` into the masked field and click **Save user**.

![Add Kick user dialog showing where to paste the session token](docs/images/kick-login.png)

### 3. Add a channel

Select the saved account, open **Channels** and click **+ Add Channel**. Type the channel login or choose a PokeIdle partner, then click **Add**. This target is shared by accounts on the selected platform. Open **Overview** to see when its balance was last verified.

![Add Channel dialog with the PatoPapao partner selected and its login filled in](docs/images/add-channel.png)

### 4. Choose which Twitch Drops to claim

In **Drops**, scroll to **Settings**. Leave **Auto-claim completed drops** on to claim eligible completed drops across your Twitch accounts. Turn it off to claim them manually in Twitch inventory. Free channel-point bonus chests are collected independently.

![Drops settings showing the auto-claim switch enabled and the campaign filters below](docs/images/drop-settings.png)

### 5. Set a spending limit for optional boosts

Automatic boost redemption starts disabled. To spend points, link the selected account in PokeIdle, open **Rewards** and click **Check availability**. Choose a boost and set all three limits. The example below allows XP boosts costing up to 200 points each, caps spending at 600 points per UTC day across this account and keeps at least 100 points in each channel.

![Example XP reward policy with limits of 200 per redemption, 600 per day and 100 kept per channel](docs/images/reward-policy.png)

Select **Enable automatic redemption** and click **Save policy** to activate it. Review purchases in **Redemption history**. To stop spending, clear the checkbox and save again.

## Storage and licenses

On Linux, account data lives under `~/.config/streampoint.farmer/profiles/` or the equivalent directory under `$XDG_CONFIG_HOME`. The `twitch/` and `kick/` directories hold platform settings and account credentials. The private `state.sqlite3` database holds reward policies, verified balances and redemption history.

The Go frontend derives from [miwidot’s Twitch project](https://github.com/miwidot/twitchpoint) and uses the [MIT license](LICENSE). The separately executed Kick helper uses GPL-3.0-only. Distribute its corresponding source and license with the helper. [Kick helper notice](native/kick-worker/NOTICE)
