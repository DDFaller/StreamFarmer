"""Install the Linux desktop launcher and user service without starting either."""
from pathlib import Path
import datetime
import os
import shutil
import subprocess
import tempfile

root = Path(__file__).resolve().parents[1]
home = Path.home()
stamp = datetime.datetime.now(datetime.timezone.utc).strftime("%Y%m%dT%H%M%S%fZ")

def install(destination, content, mode=0o644):
    destination.parent.mkdir(parents=True, exist_ok=True)
    if destination.exists():
        shutil.copy2(destination, destination.with_name(destination.name + ".backup-" + stamp))
    with tempfile.NamedTemporaryFile(dir=destination.parent, delete=False) as output:
        temporary = Path(output.name)
        output.write(content)
    temporary.chmod(mode)
    os.replace(temporary, destination)

launcher = home / ".local/bin/streampoint-launch"
install(launcher, (root / "packaging/linux/streampoint-launch").read_bytes(), 0o755)
install(home / ".config/systemd/user/streampoint.farmer.service",
        (root / "packaging/linux/streampoint.farmer.service").read_bytes())
# Desktop Exec follows desktop-entry quoting, rather than shell quoting.
quoted = str(launcher).replace("%", "%%")
for character in ('\\', '"', '`', '$'):
    quoted = quoted.replace(character, "\\" + character)
desktop = f'''[Desktop Entry]
Version=1.0
Type=Application
Name=streampoint.farmer
Comment=Restart the Twitch and Kick farmer and open its dashboard
Exec="{quoted}"
Icon=applications-internet
Terminal=false
StartupNotify=false
Categories=Network;
'''
install(home / ".local/share/applications/streampoint.farmer.desktop", desktop.encode())
desktop_directory = home / "Desktop"
try:
    configured = subprocess.check_output(["xdg-user-dir", "DESKTOP"], text=True).strip()
    if configured:
        desktop_directory = Path(configured)
except (FileNotFoundError, subprocess.CalledProcessError):
    pass
install(desktop_directory / "streampoint.farmer.desktop", desktop.encode(), 0o755)
print(f"Installed desktop icon: {desktop_directory / 'streampoint.farmer.desktop'}")
print("Installed Applications entry and streampoint.farmer.service. No process was restarted.")
