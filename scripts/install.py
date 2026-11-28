"""Install the validated Linux bundle atomically; never restart running services."""
from pathlib import Path
import datetime
import os
import shutil
import tempfile

root = Path(__file__).resolve().parents[1]
binaries = {"streampoint.farmer": root / "bin/streampoint.farmer-linux",
            "streampoint-kick": root / "bin/streampoint-kick"}
source = root / "bin/streampoint-kick-source.tar.gz"
for path in [*binaries.values(), source]:
    if not path.is_file():
        raise SystemExit(f"Missing {path}; run make build first")
bindir = Path.home() / ".local/bin"
sharedir = Path.home() / ".local/share/streampoint.farmer"
bindir.mkdir(parents=True, exist_ok=True)
sharedir.mkdir(parents=True, exist_ok=True)
stamp = datetime.datetime.now(datetime.timezone.utc).strftime("%Y%m%dT%H%M%S%fZ")
with tempfile.TemporaryDirectory(prefix=".streampoint-install-", dir=bindir) as staging:
    staging = Path(staging)
    for name, path in binaries.items():
        shutil.copy2(path, staging / name)
        (staging / name).chmod(0o755)
    for name in binaries:
        destination = bindir / name
        if destination.exists():
            shutil.copy2(destination, bindir / f"{name}-before-streampoint-{stamp}")
    # Source and license ship with the helper, without build caches or user state.
    for path in [source, root / "LICENSE"]:
        destination = sharedir / ("LICENSE-MIT" if path.name == "LICENSE" else path.name)
        temporary = sharedir / (".install-" + destination.name)
        shutil.copy2(path, temporary)
        os.replace(temporary, destination)
    for name in ["streampoint-kick", "streampoint.farmer"]:
        os.replace(staging / name, bindir / name)
print(f"Installed {bindir / 'streampoint.farmer'} and Kick helper.")
print("Existing processes were left running. Stop the old Twitch process before launching the new command.")
