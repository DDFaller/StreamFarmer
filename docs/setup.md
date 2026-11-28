# Set up streampoint.farmer

## Install and start on Linux x86_64

From the repository root, with Go 1.26.1 or newer, stable Rust with Cargo, Make and Python 3 installed, run:

```sh
make build
python3 scripts/install.py
~/.local/bin/streampoint.farmer
```

The installer puts the frontend and its Kick helper together in `~/.local/bin`. The app opens the terminal interface and serves the dashboard at <http://127.0.0.1:8080>. For the dashboard alone, start it with `~/.local/bin/streampoint.farmer --headless`. Ctrl+C stops either mode.

**Upgrading an existing installation?** Stop the previous process before starting the new one. First launch copies existing Twitch profiles into the new store and preserves the originals. To import a single Twitch configuration into an empty store, run `~/.local/bin/streampoint.farmer --profiles-dir ~/.config/streampoint.farmer/profiles --import-config /path/to/config.json`. Stop any separate Kick worker for the same account before adding it.

For a Linux desktop launcher, stop the terminal instance, run `python3 scripts/install_desktop.py` and then `systemctl --user daemon-reload`. Open **streampoint.farmer** from Applications. Closing the browser leaves the service running. Use `systemctl --user stop streampoint.farmer.service` before switching back to the terminal.

## Add an account and a channel

1. Open the dashboard, choose **Twitch** or **Kick** in **Platform**, then click **Add user**. In the terminal, use **P** to switch platforms and **U** to add a user.
2. **Twitch** users open the authorization link in a browser signed into the intended account. Authorize access, then paste the full returned URL into the masked field. Use a separate browser profile or private window for a second account.
3. **Kick** users sign into the intended account at kick.com. In browser developer tools, open **Application** (or **Storage**), find the cookies for kick.com and paste the value of **session_token** into the masked field. Treat both this value and the Twitch return URL as credentials.
4. Click **Save user**. Select the saved account, open **Channels**, click **+ Add Channel**, then choose a suggested streamer or enter a channel login. Targets apply to all accounts on that platform.
5. Open **Overview** to check the account status and the channel's last verified balance. An unread balance appears as a dash. Use **Reconnect** if login has expired. Saved accounts start automatically when the app restarts.

## Choose what gets claimed

**Free Twitch bonus chests** are claimed automatically when available while the account runs. They cost no points.

**Twitch Drops** use a shared Twitch setting. Open **Drops**, find **Settings**, and set **Auto-claim completed drops**. It defaults to on. Turning it off leaves completed drops in the account's Twitch inventory for manual claiming. The same panel can skip badge/emote-only campaigns, move them to the end of the queue, or skip subscription rewards. Check **Received** for the selected account's claimed drops.

**PokeIdle boosts** spend channel points. Automatic redemption starts disabled for each Twitch or Kick account. To enable it:

1. Link the intended platform account in PokeIdle, select that account in streampoint.farmer and open **Rewards**.
2. Click **Check availability** to read the current catalogues for configured channels without spending points.
3. Under **Reward policy**, choose **XP**, **Catch** or **Shiny**. Set **Max points per redemption**, **Max points per UTC day** across the account's channels, and **Keep per channel** for the balance to preserve after each purchase.
4. Select **Enable automatic redemption** and click **Save policy**. For example, limits of 500 per redemption, 1,000 per day and 200 kept per channel allow a 500-point purchase only if that channel has at least 700 points and sufficient daily budget remains.
5. Review **Redemption history**. The scheduler can redeem repeatedly and stack boost hours. The daily budget resets at midnight UTC. To stop automatic spending, clear **Enable automatic redemption** and save again.

An uncertain redemption pauses spending for that account across restarts. Check the platform's redemption history before choosing **Verified redeemed** or **Verified not sent**. A delayed in-game boost alone cannot establish whether the platform deducted points.
