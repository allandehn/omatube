#!/usr/bin/python3
"""Headless unit and integration tests for omatube."""

import hashlib
import importlib.machinery
import importlib.util
import json
import os
import pathlib
import shlex
import shutil
import socket
import subprocess
import tempfile
import time
import unittest

REPO_ROOT = pathlib.Path(__file__).resolve().parent.parent
OMATUBE_BIN = pathlib.Path(os.environ.get("OMATUBE_BIN") or (REPO_ROOT / "bin" / "omatube"))
OMATUBE_SYNC_BIN = REPO_ROOT / "bin" / "omatube-sync"
LUA_SCRIPT = REPO_ROOT / "share" / "youtube-progress-sync.lua"
ICON_SVG = REPO_ROOT / "share" / "omatube-symbolic.svg"
PLUGIN_DIR = REPO_ROOT / "share" / "omarchy-plugin" / "allandehn.omatube"
INSTALL_SCRIPT = REPO_ROOT / "install.sh"
RELEASE_SCRIPT = REPO_ROOT / "scripts" / "release.sh"


def load_sync_module():
    loader = importlib.machinery.SourceFileLoader("omatube_sync_mod", str(OMATUBE_SYNC_BIN))
    spec = importlib.util.spec_from_loader("omatube_sync_mod", loader)
    mod = importlib.util.module_from_spec(spec)
    loader.exec_module(mod)
    return mod


def make_notify_stub(tmp_dir: pathlib.Path) -> tuple[pathlib.Path, pathlib.Path]:
    """Create a stub omarchy-notification-send recording JSON argv lines."""
    bin_dir = tmp_dir / "stub-bin"
    bin_dir.mkdir(parents=True, exist_ok=True)
    record_file = tmp_dir / "notify-calls.jsonl"
    stub = bin_dir / "omarchy-notification-send"
    stub.write_text(
        "#!/usr/bin/python3\n"
        "import json, pathlib, sys\n"
        f"p = pathlib.Path({str(record_file)!r})\n"
        "with p.open('a', encoding='utf-8') as f:\n"
        "    f.write(json.dumps(sys.argv[1:]) + '\\n')\n"
        "if '-p' in sys.argv[1:]:\n"
        "    print('42')\n",
        encoding="utf-8",
    )
    stub.chmod(0o755)
    return bin_dir, record_file


def read_notify_calls(record_file: pathlib.Path, wait_for: int = 0) -> list[list[str]]:
    if wait_for > 0:
        for _ in range(30):
            if record_file.exists() and len(record_file.read_text(encoding="utf-8").splitlines()) >= wait_for:
                break
            time.sleep(0.1)
    if not record_file.exists():
        return []
    return [json.loads(line) for line in record_file.read_text(encoding="utf-8").splitlines() if line.strip()]


class TestOmatube(unittest.TestCase):
    _temp_bin_dir = None

    @classmethod
    def setUpClass(cls):
        global OMATUBE_BIN
        if not OMATUBE_BIN.is_file():
            cls._temp_bin_dir = tempfile.TemporaryDirectory()
            stage = pathlib.Path(cls._temp_bin_dir.name)
            (stage / "bin").mkdir(parents=True, exist_ok=True)
            (stage / "share").symlink_to(REPO_ROOT / "share")
            built = stage / "bin" / "omatube"
            subprocess.run(
                ["go", "build", "-o", str(built), "./cmd/omatube"],
                cwd=str(REPO_ROOT),
                check=True,
            )
            OMATUBE_BIN = built

    @classmethod
    def tearDownClass(cls):
        if cls._temp_bin_dir is not None:
            cls._temp_bin_dir.cleanup()

    def test_url_canonicalization_and_timestamps(self):
        cases = [
            ("https://youtu.be/UIcS6PxnDnQ", "https://www.youtube.com/watch?v=UIcS6PxnDnQ", None),
            ("https://youtu.be/UIcS6PxnDnQ?si=abc&t=2053", "https://www.youtube.com/watch?v=UIcS6PxnDnQ", "2053"),
            ("https://www.youtube.com/watch?v=UIcS6PxnDnQ&t=34m13s&feature=shared", "https://www.youtube.com/watch?v=UIcS6PxnDnQ", "2053"),
            ("https://m.youtube.com/watch?v=UIcS6PxnDnQ&t=1h2m3s", "https://www.youtube.com/watch?v=UIcS6PxnDnQ", "3723"),
            ("https://youtube.com/shorts/UIcS6PxnDnQ?t=0", "https://www.youtube.com/watch?v=UIcS6PxnDnQ", "0"),
            ("https://www.youtube.com/live/UIcS6PxnDnQ?start=90", "https://www.youtube.com/watch?v=UIcS6PxnDnQ", "90"),
            ("https://www.youtube-nocookie.com/embed/UIcS6PxnDnQ#t=1m30s", "https://www.youtube.com/watch?v=UIcS6PxnDnQ", "90"),
            ("https://vimeo.com/123456", "https://vimeo.com/123456", None),
        ]
        with tempfile.TemporaryDirectory() as tmp:
            env = os.environ.copy()
            env["HOME"] = tmp
            env["XDG_RUNTIME_DIR"] = tmp
            for raw, expected_url, expected_start in cases:
                with self.subTest(raw=raw):
                    res = subprocess.run(
                        [str(OMATUBE_BIN), "--dry-run", raw],
                        capture_output=True, text=True, env=env, check=True,
                    )
                    tokens = shlex.split(res.stdout.strip())
                    self.assertEqual(tokens[-1], expected_url)
                    if expected_start is None:
                        self.assertFalse(any(t.startswith("--start=") for t in tokens), tokens)
                    else:
                        self.assertIn(f"--start={expected_start}", tokens)

    def test_dry_run_clipboard_and_resume_last(self):
        with tempfile.TemporaryDirectory() as tmp:
            env = os.environ.copy()
            env["HOME"] = tmp
            env["XDG_RUNTIME_DIR"] = tmp

            res = subprocess.run(
                [str(OMATUBE_BIN), "--dry-run", "https://youtu.be/UIcS6PxnDnQ?t=2053"],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertIn("--wayland-app-id=dk.allandehn.mpv-youtube", res.stdout)
            self.assertIn("--ytdl-raw-options-append=cookies-from-browser=", res.stdout)
            self.assertIn("--start=2053", res.stdout)
            self.assertIn("https://www.youtube.com/watch?v=UIcS6PxnDnQ", res.stdout)

            vimeo = subprocess.run(
                [str(OMATUBE_BIN), "--dry-run", "https://vimeo.com/123456"],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertNotIn("cookies-from-browser", vimeo.stdout)

            cfg_file = pathlib.Path(tmp) / ".config/omatube/config.toml"
            cfg_file.parent.mkdir(parents=True, exist_ok=True)
            cfg_file.write_text('[playback]\nuse_cookies = false\n', encoding="utf-8")
            no_cookies = subprocess.run(
                [str(OMATUBE_BIN), "--dry-run", "https://youtu.be/UIcS6PxnDnQ"],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertNotIn("cookies-from-browser", no_cookies.stdout)

            cfg_file.write_text('[playback]\nuse_cookies = true\nbrowser = "firefox"\nkeyring = ""\n', encoding="utf-8")
            ff_cookies = subprocess.run(
                [str(OMATUBE_BIN), "--dry-run", "https://youtu.be/UIcS6PxnDnQ"],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertIn("--ytdl-raw-options-append=cookies-from-browser=firefox", ff_cookies.stdout)
            cfg_file.unlink()

            bad = subprocess.run(
                [str(OMATUBE_BIN), "--dry-run", "not a url"],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertIn("IGNORED:", bad.stdout)

            missing = subprocess.run(
                [str(OMATUBE_BIN), "--dry-run", "--resume-last"],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertIn("IGNORED:", missing.stdout)

            state_dir = pathlib.Path(tmp) / ".local/state/mpv"
            state_dir.mkdir(parents=True, exist_ok=True)
            (state_dir / "last-youtube-url").write_text("https://www.youtube.com/watch?v=UIcS6PxnDnQ\n", encoding="utf-8")

            resumed = subprocess.run(
                [str(OMATUBE_BIN), "--dry-run", "--resume-last"],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertIn("--wayland-app-id=dk.allandehn.mpv-youtube", resumed.stdout)
            self.assertNotIn("--start=", resumed.stdout)
            self.assertIn("https://www.youtube.com/watch?v=UIcS6PxnDnQ", resumed.stdout)

    def test_audio_flags_and_soft_config_default(self):
        canonical = "https://www.youtube.com/watch?v=UIcS6PxnDnQ"
        digest = hashlib.md5(canonical.encode("utf-8")).hexdigest().upper()

        with tempfile.TemporaryDirectory() as tmp:
            home = pathlib.Path(tmp)
            env = os.environ.copy()
            env["HOME"] = tmp
            env["XDG_RUNTIME_DIR"] = tmp

            # CLI --mono and --stereo on default config
            res_mono = subprocess.run(
                [str(OMATUBE_BIN), "--dry-run", "--mono", canonical],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertIn("--audio-channels=mono", res_mono.stdout)

            res_stereo = subprocess.run(
                [str(OMATUBE_BIN), "--dry-run", "--stereo", canonical],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertIn("--audio-channels=auto-safe", res_stereo.stdout)

            # Configure soft default audio = "mono"
            cfg_file = home / ".config/omatube/config.toml"
            cfg_file.parent.mkdir(parents=True, exist_ok=True)
            cfg_file.write_text('[playback]\naudio = "mono"\n', encoding="utf-8")

            # Without watch_later entry -> soft default applies --audio-channels=mono
            res_cfg = subprocess.run(
                [str(OMATUBE_BIN), "--dry-run", canonical],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertIn("--audio-channels=mono", res_cfg.stdout)

            # With watch_later audio-channels=auto-safe -> soft default yields to Ctrl+m choice
            wl_dir = home / ".local/state/mpv/watch_later"
            wl_dir.mkdir(parents=True, exist_ok=True)
            (wl_dir / digest).write_text("start=120.0\naudio-channels=auto-safe\n", encoding="utf-8")
            (home / ".local/state/mpv/last-youtube-url").write_text(canonical + "\n", encoding="utf-8")

            res_yield = subprocess.run(
                [str(OMATUBE_BIN), "--dry-run", "--resume-last"],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertNotIn("--audio-channels=", res_yield.stdout)

            # Explicit CLI --mono still overrides watch_later
            res_hard = subprocess.run(
                [str(OMATUBE_BIN), "--dry-run", "--resume-last", "--mono"],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertIn("--audio-channels=mono", res_hard.stdout)

    def test_setup_and_remove_idempotent_and_custom_config(self):
        with tempfile.TemporaryDirectory() as tmp:
            home = pathlib.Path(tmp)
            mpv_conf = home / ".config/mpv/mpv.conf"
            mpv_conf.parent.mkdir(parents=True, exist_ok=True)
            mpv_conf.write_text("volume=80\n", encoding="utf-8")

            input_conf = home / ".config/mpv/input.conf"
            input_conf.write_text("SPACE cycle pause\n", encoding="utf-8")

            hypr_conf = home / ".config/hypr/hyprland.lua"
            hypr_conf.parent.mkdir(parents=True, exist_ok=True)
            hypr_conf.write_text("-- existing user config\n", encoding="utf-8")

            bindings_conf = home / ".config/hypr/bindings.lua"
            bindings_conf.write_text("-- existing bindings\n", encoding="utf-8")

            env = os.environ.copy()
            env["HOME"] = tmp

            subprocess.run([str(OMATUBE_BIN), "setup", "--no-reload"], env=env, check=True, capture_output=True)

            cfg_file = home / ".config/omatube/config.toml"
            self.assertTrue(cfg_file.is_file())
            self.assertIn("Ctrl+m", cfg_file.read_text(encoding="utf-8"))

            lua_link = home / ".config/mpv/scripts/youtube-progress-sync.lua"
            self.assertTrue(lua_link.is_symlink())
            self.assertEqual(lua_link.resolve(), LUA_SCRIPT.resolve())

            icon_link = home / ".local/share/icons/hicolor/scalable/apps/omatube-symbolic.svg"
            self.assertTrue(icon_link.is_symlink())
            self.assertEqual(icon_link.resolve(), ICON_SVG.resolve())

            plugin_link = home / ".config/omarchy/plugins/allandehn.omatube"
            self.assertTrue(plugin_link.is_symlink())
            self.assertEqual(plugin_link.resolve(), PLUGIN_DIR.resolve())

            first_mpv = mpv_conf.read_text(encoding="utf-8")
            first_input = input_conf.read_text(encoding="utf-8")
            first_hypr = hypr_conf.read_text(encoding="utf-8")
            first_bindings = bindings_conf.read_text(encoding="utf-8")
            first_ytdlp = (home / ".config/yt-dlp/config").read_text(encoding="utf-8")

            self.assertIn("volume=80", first_mpv)
            self.assertIn("watch-later-options-append=audio-channels", first_mpv)
            self.assertIn("Ctrl+m cycle-values audio-channels", first_input)
            self.assertIn("--js-runtimes node", first_ytdlp)
            self.assertIn(r"dk\\.allandehn\\.mpv-youtube", first_hypr)
            self.assertIn("SUPER + SHIFT + Y", first_bindings)
            self.assertIn("SUPER + CTRL + SHIFT + Y", first_bindings)
            self.assertNotIn("SUPER + ALT + Y", first_bindings)

            # Second setup run must be strictly idempotent
            subprocess.run([str(OMATUBE_BIN), "setup", "--no-reload"], env=env, check=True, capture_output=True)
            self.assertEqual(mpv_conf.read_text(encoding="utf-8"), first_mpv)
            self.assertEqual(input_conf.read_text(encoding="utf-8"), first_input)
            self.assertEqual(hypr_conf.read_text(encoding="utf-8"), first_hypr)
            self.assertEqual(bindings_conf.read_text(encoding="utf-8"), first_bindings)

            # Custom config.toml edits are preserved and applied on re-setup
            custom_toml = (
                '[window]\nworkspace = "3"\nsilent = false\nfloat = true\nwidth = 1600\nheight = 900\n'
                '[bindings]\nlaunch = "SUPER + Y"\nresume = "SUPER + ALT + Y"\n'
            )
            cfg_file.write_text(custom_toml, encoding="utf-8")
            subprocess.run([str(OMATUBE_BIN), "setup", "--no-reload"], env=env, check=True, capture_output=True)
            self.assertEqual(cfg_file.read_text(encoding="utf-8"), custom_toml)
            self.assertIn('workspace = "3"', hypr_conf.read_text(encoding="utf-8"))
            self.assertIn("size = { 1600, 900 }", hypr_conf.read_text(encoding="utf-8"))
            self.assertIn("SUPER + ALT + Y", bindings_conf.read_text(encoding="utf-8"))

            # Remove strips blocks cleanly while preserving user lines and config.toml
            res_rm = subprocess.run(
                [str(OMATUBE_BIN), "remove", "--no-reload"],
                env=env, check=True, capture_output=True, text=True,
            )
            self.assertIn("omatube-history.json", res_rm.stdout)
            self.assertFalse(lua_link.exists())
            self.assertFalse(icon_link.exists())
            self.assertFalse(plugin_link.exists())
            self.assertTrue(cfg_file.exists())
            self.assertEqual(mpv_conf.read_text(encoding="utf-8"), "volume=80\n")
            self.assertEqual(input_conf.read_text(encoding="utf-8"), "SPACE cycle pause\n")
            self.assertEqual(hypr_conf.read_text(encoding="utf-8"), "-- existing user config\n")
            self.assertEqual(bindings_conf.read_text(encoding="utf-8"), "-- existing bindings\n")
            self.assertEqual((home / ".config/yt-dlp/config").read_text(encoding="utf-8"), "")

        # Real directory already at ~/.config/omarchy/plugins/allandehn.omatube must be preserved (no .bak file, setup succeeds)
        with tempfile.TemporaryDirectory() as real_tmp:
            real_home = pathlib.Path(real_tmp)
            real_plugin_dir = real_home / ".config/omarchy/plugins/allandehn.omatube"
            real_plugin_dir.mkdir(parents=True, exist_ok=True)
            (real_plugin_dir / "custom.qml").write_text("// user files\n", encoding="utf-8")
            real_env = os.environ.copy()
            real_env["HOME"] = real_tmp
            subprocess.run([str(OMATUBE_BIN), "setup", "--no-reload"], env=real_env, check=True, capture_output=True)
            self.assertTrue(real_plugin_dir.is_dir() and not real_plugin_dir.is_symlink())
            self.assertEqual((real_plugin_dir / "custom.qml").read_text(encoding="utf-8"), "// user files\n")
            self.assertEqual(list(real_plugin_dir.parent.glob("*.bak.*")), [])
            subprocess.run([str(OMATUBE_BIN), "remove", "--no-reload"], env=real_env, check=True, capture_output=True)
            self.assertTrue(real_plugin_dir.is_dir() and (real_plugin_dir / "custom.qml").is_file())

        # Write error during setup (~/.config/mpv is a regular file) must fail non-zero and not claim success
        with tempfile.TemporaryDirectory() as err_tmp:
            err_home = pathlib.Path(err_tmp)
            (err_home / ".config").mkdir(parents=True, exist_ok=True)
            (err_home / ".config/mpv").write_text("blocker\n", encoding="utf-8")
            err_env = os.environ.copy()
            err_env["HOME"] = err_tmp
            res_fail = subprocess.run(
                [str(OMATUBE_BIN), "setup", "--no-reload"],
                env=err_env, capture_output=True, text=True, check=False,
            )
            self.assertNotEqual(res_fail.returncode, 0)
            self.assertNotIn("omatube setup complete.", res_fail.stdout)
            self.assertIn("setup failed", res_fail.stderr)

    def test_sync_disabled_in_config(self):
        with tempfile.TemporaryDirectory() as tmp:
            cfg = pathlib.Path(tmp) / ".config/omatube/config.toml"
            cfg.parent.mkdir(parents=True, exist_ok=True)
            cfg.write_text("[playback]\nsync_youtube = false\n", encoding="utf-8")
            env = os.environ.copy()
            env["HOME"] = tmp
            res = subprocess.run(
                [str(OMATUBE_SYNC_BIN), "--dry-run", "UIcS6PxnDnQ", "10", "20"],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertIn("sync_youtube=False", res.stdout)

    def test_ipc_pause_and_lua_load(self):
        if not shutil.which("mpv"):
            self.skipTest("mpv not installed")

        with tempfile.TemporaryDirectory() as tmp:
            runtime = pathlib.Path(tmp)
            sock_dir = runtime / "mpv-youtube"
            sock_dir.mkdir(parents=True, exist_ok=True)
            sock_path = sock_dir / "test.sock"
            stale_path = sock_dir / "stale.sock"

            s = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
            s.bind(str(stale_path))
            s.close()

            proc = subprocess.Popen(
                [
                    "mpv",
                    "--vo=null",
                    "--ao=null",
                    "--no-terminal",
                    f"--script={LUA_SCRIPT}",
                    f"--input-ipc-server={sock_path}",
                    "av://lavfi:color=c=black:s=16x16:d=30",
                ],
                stdout=subprocess.DEVNULL,
                stderr=subprocess.PIPE,
                text=True,
            )
            try:
                for _ in range(30):
                    if sock_path.exists():
                        break
                    time.sleep(0.1)
                self.assertTrue(sock_path.exists(), "mpv IPC socket did not appear")

                def get_pause():
                    with socket.socket(socket.AF_UNIX, socket.SOCK_STREAM) as c:
                        c.settimeout(1.0)
                        c.connect(str(sock_path))
                        c.sendall(b'{"command": ["get_property", "pause"]}\n')
                        return json.loads(c.recv(4096).decode().splitlines()[0])

                self.assertFalse(get_pause()["data"])

                stub_bin = runtime / "stub-bin"
                stub_bin.mkdir(parents=True, exist_ok=True)
                mpv_stub = stub_bin / "mpv"
                mpv_stub.write_text("#!/bin/sh\nexit 0\n", encoding="utf-8")
                mpv_stub.chmod(0o755)
                uwsm_stub = stub_bin / "uwsm-app"
                uwsm_stub.write_text("#!/bin/sh\nexit 0\n", encoding="utf-8")
                uwsm_stub.chmod(0o755)

                cfg_dir = runtime / ".config" / "omatube"
                cfg_dir.mkdir(parents=True, exist_ok=True)
                (cfg_dir / "config.toml").write_text("[playback]\nsingle_instance = false\n", encoding="utf-8")

                env = os.environ.copy()
                env["HOME"] = tmp
                env["XDG_RUNTIME_DIR"] = tmp
                env["PATH"] = f"{stub_bin}:{env.get('PATH', '')}"
                subprocess.run(
                    [str(OMATUBE_BIN), "https://youtu.be/UIcS6PxnDnQ"],
                    env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, check=True,
                )

                is_paused = False
                deadline = time.monotonic() + 2.0
                while time.monotonic() < deadline:
                    is_paused = bool(get_pause().get("data"))
                    if is_paused:
                        break
                    time.sleep(0.05)
                self.assertTrue(is_paused)
                self.assertFalse(stale_path.exists())
            finally:
                proc.terminate()
                try:
                    _, stderr_out = proc.communicate(timeout=3)
                except subprocess.TimeoutExpired:
                    proc.kill()
                    _, stderr_out = proc.communicate()
                self.assertNotIn("youtube-progress-sync", stderr_out)

    def test_notification_flags_in_dry_run(self):
        with tempfile.TemporaryDirectory() as tmp:
            env = os.environ.copy()
            env["HOME"] = tmp
            env["XDG_RUNTIME_DIR"] = tmp

            res = subprocess.run(
                [str(OMATUBE_BIN), "--dry-run", "https://youtu.be/UIcS6PxnDnQ"],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertIn(f"--log-file={tmp}/.local/state/mpv/omatube.log", res.stdout)
            self.assertIn("--script-opts-append=omatube-active=yes", res.stdout)
            self.assertIn("--script-opts-append=omatube-notifications=yes", res.stdout)
            self.assertIn(f"--script-opts-append=omatube-runtime_dir={tmp}/mpv-youtube", res.stdout)
            self.assertNotIn("omatube-started_at=yes", res.stdout)

            res_ts = subprocess.run(
                [str(OMATUBE_BIN), "--dry-run", "https://youtu.be/UIcS6PxnDnQ?t=768"],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertIn("--script-opts-append=omatube-started_at=yes", res_ts.stdout)

            res_ts0 = subprocess.run(
                [str(OMATUBE_BIN), "--dry-run", "https://youtu.be/UIcS6PxnDnQ?t=0"],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertNotIn("omatube-started_at=yes", res_ts0.stdout)

            cfg_file = pathlib.Path(tmp) / ".config/omatube/config.toml"
            cfg_file.parent.mkdir(parents=True, exist_ok=True)
            cfg_file.write_text("[playback]\nnotifications = false\n", encoding="utf-8")
            res_off = subprocess.run(
                [str(OMATUBE_BIN), "--dry-run", "https://youtu.be/UIcS6PxnDnQ"],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertIn("--script-opts-append=omatube-notifications=no", res_off.stdout)

    def test_notify_helper_args_and_print_id(self):
        with tempfile.TemporaryDirectory() as tmp:
            tmp_path = pathlib.Path(tmp)
            bin_dir, record_file = make_notify_stub(tmp_path)
            mpv_args_file = tmp_path / "mpv-args.json"
            mpv_stub = bin_dir / "mpv"
            mpv_stub.write_text(
                "#!/usr/bin/python3\n"
                "import json, pathlib, sys\n"
                f"pathlib.Path({str(mpv_args_file)!r}).write_text(json.dumps(sys.argv[1:]), encoding='utf-8')\n",
                encoding="utf-8",
            )
            mpv_stub.chmod(0o755)
            uwsm_stub = bin_dir / "uwsm-app"
            uwsm_stub.write_text("#!/bin/sh\nshift\nexec \"$@\"\n", encoding="utf-8")
            uwsm_stub.chmod(0o755)

            env = os.environ.copy()
            env["HOME"] = tmp
            env["XDG_RUNTIME_DIR"] = tmp
            env["PATH"] = f"{bin_dir}:{env.get('PATH', '')}"

            subprocess.run(
                [str(OMATUBE_BIN), "https://youtu.be/UIcS6PxnDnQ"],
                env=env, check=True, capture_output=True, text=True,
            )

            calls = read_notify_calls(record_file)
            self.assertEqual(len(calls), 1)
            self.assertEqual(
                calls[0],
                [
                    "--app-name", "omatube", "-i", "omatube-symbolic",
                    "-u", "low", "--transient", "-p", "Omatube", "Loading video…",
                ],
            )
            mpv_args = json.loads(mpv_args_file.read_text(encoding="utf-8"))
            self.assertIn("--script-opts-append=omatube-notify_id=42", mpv_args)

    def test_sync_error_notification(self):
        sync_mod = load_sync_module()
        with tempfile.TemporaryDirectory() as tmp:
            tmp_path = pathlib.Path(tmp)
            bin_dir, record_file = make_notify_stub(tmp_path)
            old_home = os.environ.get("HOME")
            old_path = os.environ.get("PATH", "")
            os.environ["HOME"] = tmp
            os.environ["PATH"] = f"{bin_dir}:{old_path}"
            try:
                sync_mod.notify_error("Omatube sync failed", "Test failure")
            finally:
                os.environ["PATH"] = old_path
                if old_home is None:
                    os.environ.pop("HOME", None)
                else:
                    os.environ["HOME"] = old_home

            calls = read_notify_calls(record_file)
            self.assertEqual(len(calls), 1)
            expected_log = f"{tmp}/.local/state/mpv/yt-sync.log"
            self.assertEqual(
                calls[0],
                [
                    "--app-name", "omatube", "-i", "omatube-symbolic", "-u", "critical",
                    "Omatube sync failed",
                    "Test failure. Check log: ~/.local/state/mpv/yt-sync.log",
                    "--exec", "omarchy-launch-editor", expected_log,
                ],
            )

    def test_lua_notifications_playing_error_and_non_omatube(self):
        if not shutil.which("mpv"):
            self.skipTest("mpv not installed")

        with tempfile.TemporaryDirectory() as tmp:
            tmp_path = pathlib.Path(tmp)
            bin_dir, record_file = make_notify_stub(tmp_path)
            quit_lua = tmp_path / "quit_on_load.lua"
            quit_lua.write_text(
                'mp.register_event("playback-restart", function() mp.add_timeout(0.05, function() mp.command("quit") end) end)\n',
                encoding="utf-8",
            )

            env = os.environ.copy()
            env["HOME"] = tmp
            env["PATH"] = f"{bin_dir}:{env.get('PATH', '')}"

            # 1. file-loaded -> "Now playing" toast replacing id 42
            subprocess.run(
                [
                    "mpv", "--no-config", "--vo=null", "--ao=null", "--no-terminal",
                    f"--script={LUA_SCRIPT}", f"--script={quit_lua}",
                    "--script-opts-append=omatube-active=yes",
                    "--script-opts-append=omatube-notify_id=42",
                    "--script-opts-append=omatube-notifications=yes",
                    "--script-opts-append=omatube-workspace=special:scratchpad",
                    "av://lavfi:color=c=black:s=16x16:d=5",
                ],
                env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, check=False,
            )
            calls = read_notify_calls(record_file, wait_for=1)
            self.assertEqual(len(calls), 1)
            self.assertIn("-i", calls[0])
            self.assertIn("omatube-symbolic", calls[0])
            self.assertNotIn("--image", calls[0])
            self.assertIn("--transient", calls[0])
            self.assertIn("-r", calls[0])
            self.assertIn("42", calls[0])
            self.assertTrue(any(arg == "Now playing" or arg.startswith("Now playing · ") for arg in calls[0]))
            self.assertIn("--exec", calls[0])
            self.assertEqual(calls[0][-4:], ["hyprctl", "dispatch", "togglespecialworkspace", "scratchpad"])

            # 2. end-file error -> persistent critical toast with log path & editor exec (even with notifications=no)
            record_file.unlink()
            log_file = tmp_path / ".local/state/mpv/omatube.log"
            log_file.parent.mkdir(parents=True, exist_ok=True)
            subprocess.run(
                [
                    "mpv", "--no-config", "--vo=null", "--ao=null", "--no-terminal",
                    f"--script={LUA_SCRIPT}",
                    f"--log-file={log_file}",
                    "--script-opts-append=omatube-active=yes",
                    "--script-opts-append=omatube-notify_id=42",
                    f"--script-opts-append=omatube-log_file={log_file}",
                    "--script-opts-append=omatube-notifications=no",
                    str(tmp_path / "missing.mp4"),
                ],
                env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, check=False,
            )
            calls = read_notify_calls(record_file, wait_for=1)
            self.assertEqual(len(calls), 1)
            self.assertIn("critical", calls[0])
            self.assertNotIn("--transient", calls[0])
            self.assertIn("Omatube playback failed", calls[0])
            self.assertTrue(any("Check log: ~/.local/state/mpv/omatube.log" in arg for arg in calls[0]))
            self.assertEqual(calls[0][-3:], ["--exec", "omarchy-launch-editor", str(log_file)])
            self.assertTrue(log_file.exists() and log_file.stat().st_size > 0)

            # 3. Non-omatube mpv -> zero notifications
            record_file.unlink()
            subprocess.run(
                [
                    "mpv", "--no-config", "--vo=null", "--ao=null", "--no-terminal",
                    f"--script={LUA_SCRIPT}",
                    str(tmp_path / "missing.mp4"),
                ],
                env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, check=False,
            )
            time.sleep(0.3)
            self.assertEqual(read_notify_calls(record_file), [])

    def test_lua_progress_hero_started_at_and_resuming(self):
        if not shutil.which("mpv") or not shutil.which("ffmpeg"):
            self.skipTest("mpv or ffmpeg not installed")

        with tempfile.TemporaryDirectory() as tmp:
            tmp_path = pathlib.Path(tmp)
            bin_dir, record_file = make_notify_stub(tmp_path)
            runtime_dir = tmp_path / "mpv-youtube"
            runtime_dir.mkdir(parents=True, exist_ok=True)
            theme_dir = tmp_path / ".local/state/omarchy/current/theme"
            theme_dir.mkdir(parents=True, exist_ok=True)
            (theme_dir / "colors.toml").write_text('foreground = "#eee2cc"\naccent = "#77baf3"\n', encoding="utf-8")

            vid = tmp_path / "sample.mkv"
            subprocess.run(
                [
                    "ffmpeg", "-y", "-f", "lavfi", "-i", "color=c=black:s=16x16:r=1:d=5464",
                    "-c:v", "libx264", "-preset", "ultrafast", "-g", "10", str(vid),
                ],
                stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, check=True,
            )

            quit_lua = tmp_path / "quit_on_load.lua"
            quit_lua.write_text(
                'mp.register_event("playback-restart", function() mp.add_timeout(0.05, function() mp.command("quit") end) end)\n',
                encoding="utf-8",
            )

            env = os.environ.copy()
            env["HOME"] = tmp
            env["XDG_RUNTIME_DIR"] = tmp
            env["PATH"] = f"{bin_dir}:{env.get('PATH', '')}"

            # 0. Fresh start (pos = 0, dur = 5464s -> "Now playing · 1h 31m", static symbolic icon)
            subprocess.run(
                [
                    "mpv", "--no-config", "--vo=null", "--ao=null", "--no-terminal",
                    f"--script={LUA_SCRIPT}", f"--script={quit_lua}",
                    "--script-opts-append=omatube-active=yes",
                    "--script-opts-append=omatube-notifications=yes",
                    f"--script-opts-append=omatube-runtime_dir={runtime_dir}",
                    str(vid),
                ],
                env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, check=False,
            )
            calls = read_notify_calls(record_file, wait_for=1)
            self.assertEqual(len(calls), 1)
            self.assertIn("-i", calls[0])
            self.assertIn("omatube-symbolic", calls[0])
            self.assertNotIn("--image", calls[0])
            self.assertIn("Now playing · 1h 31m", calls[0])

            # 1. Explicit timestamp (?t=12m48s -> --start=768, started_at=yes)
            record_file.unlink()
            subprocess.run(
                [
                    "mpv", "--no-config", "--vo=null", "--ao=null", "--no-terminal",
                    "--start=768",
                    f"--script={LUA_SCRIPT}", f"--script={quit_lua}",
                    "--script-opts-append=omatube-active=yes",
                    "--script-opts-append=omatube-notifications=yes",
                    "--script-opts-append=omatube-started_at=yes",
                    f"--script-opts-append=omatube-runtime_dir={runtime_dir}",
                    str(vid),
                ],
                env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, check=False,
            )
            calls = read_notify_calls(record_file, wait_for=1)
            self.assertEqual(len(calls), 1)
            self.assertIn("Now playing · 12m 48s (1h 18m left)", calls[0])
            self.assertIn("--image", calls[0])
            img_path = pathlib.Path(calls[0][calls[0].index("--image") + 1])
            self.assertTrue(img_path.is_file())
            svg_text = img_path.read_text(encoding="utf-8")
            self.assertIn("A26 26", svg_text)
            self.assertIn('fill="#eee2cc"', svg_text)
            self.assertIn('width="6.5"', svg_text)

            # 2. Watch-later resume (no started_at, plus shell.toml [notifications] text override)
            record_file.unlink()
            (theme_dir / "shell.toml").write_text('[notifications]\ntext = "#c0caf5"\n', encoding="utf-8")
            wl_dir = tmp_path / "watch_later"
            wl_dir.mkdir(parents=True, exist_ok=True)
            digest = hashlib.md5(str(vid).encode("utf-8")).hexdigest().upper()
            (wl_dir / digest).write_text("start=768.0\n", encoding="utf-8")

            subprocess.run(
                [
                    "mpv", "--no-config", "--vo=null", "--ao=null", "--no-terminal",
                    f"--watch-later-directory={wl_dir}",
                    "--resume-playback=yes",
                    f"--script={LUA_SCRIPT}", f"--script={quit_lua}",
                    "--script-opts-append=omatube-active=yes",
                    "--script-opts-append=omatube-notifications=yes",
                    f"--script-opts-append=omatube-runtime_dir={runtime_dir}",
                    str(vid),
                ],
                env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, check=False,
            )
            calls = read_notify_calls(record_file, wait_for=1)
            self.assertEqual(len(calls), 1)
            self.assertIn("Resuming · 12m 48s (1h 18m left)", calls[0])
            self.assertIn("--image", calls[0])
            img_path2 = pathlib.Path(calls[0][calls[0].index("--image") + 1])
            self.assertTrue(img_path2.is_file())
            self.assertIn('fill="#c0caf5"', img_path2.read_text(encoding="utf-8"))

            # 3. Stale hero icon cleanup keeps fresh files and removes expired ones on launch
            stale = runtime_dir / "hero-old.svg"
            stale.write_text("<svg/>", encoding="utf-8")
            old_ts = time.time() - 120
            os.utime(stale, (old_ts, old_ts))
            mpv_stub = bin_dir / "mpv"
            mpv_stub.write_text("#!/bin/sh\nexit 0\n", encoding="utf-8")
            mpv_stub.chmod(0o755)
            uwsm_stub = bin_dir / "uwsm-app"
            uwsm_stub.write_text("#!/bin/sh\nshift\nexec \"$@\"\n", encoding="utf-8")
            uwsm_stub.chmod(0o755)
            env_launch = env.copy()
            env_launch["XDG_RUNTIME_DIR"] = tmp
            subprocess.run(
                [str(OMATUBE_BIN), "https://youtu.be/UIcS6PxnDnQ"],
                env=env_launch, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, check=True,
            )
            self.assertFalse(stale.exists())
            self.assertTrue(img_path2.exists())

    def test_hyprland_cascade_rule_and_lua_behavior(self):
        def setup_and_read_rule(toml_text: str) -> str:
            with tempfile.TemporaryDirectory() as tmp:
                cfg_file = pathlib.Path(tmp) / ".config/omatube/config.toml"
                cfg_file.parent.mkdir(parents=True, exist_ok=True)
                cfg_file.write_text(toml_text, encoding="utf-8")
                env = os.environ.copy()
                env["HOME"] = tmp
                subprocess.run([str(OMATUBE_BIN), "setup", "--no-reload"], env=env, check=True, capture_output=True)
                text = (pathlib.Path(tmp) / ".config/hypr/hyprland.lua").read_text(encoding="utf-8")
                start = text.index("-- omatube: begin\n") + len("-- omatube: begin\n")
                end = text.index("\n-- omatube: end")
                return text[start:end]

        # 1. cascade_step = 0 disables cascading and falls back to simple center = true
        plain = setup_and_read_rule("[window]\ncascade_step = 0\n")
        self.assertIn("center = true,", plain)
        self.assertNotIn("hl.on(", plain)

        # 2. Tiled window rule omits cascade logic
        tiled = setup_and_read_rule('[window]\nfloat = false\nworkspace = "2"\nsilent = false\ncascade_step = 32\n')
        self.assertIn("tile = true,", tiled)
        self.assertNotIn("hl.on(", tiled)

        # 3. Execute generated cascading Lua rule in real lua interpreter against mock hl/o
        lua_bin = shutil.which("lua") or shutil.which("luajit")
        if not lua_bin:
            self.skipTest("lua not installed")

        rule_lua = setup_and_read_rule(
            '[window]\nworkspace = "special:scratchpad"\nsilent = true\nfloat = true\n'
            'width = 1280\nheight = 720\nkeep_aspect_ratio = true\ncascade_step = 32\n'
        )

        harness = (
            "local handlers = {}\n"
            "local moves = {}\n"
            "local o_calls = 0\n"
            "local initial_windows = {}\n"
            "o = {\n"
            "  window = function(cls, r)\n"
            "    o_calls = o_calls + 1\n"
            "    table.insert(moves, r.move)\n"
            "  end\n"
            "}\n"
            "hl = {\n"
            "  get_windows = function() return initial_windows end,\n"
            "  on = function(ev, fn) handlers[ev] = fn end,\n"
            "  window_rule = function(r) table.insert(moves, r.move) end,\n"
            "}\n"
            + rule_lua
            + "\n"
            '-- Open 3 omatube windows + 1 unrelated window\n'
            'handlers["window.open"]({ class = "dk.allandehn.mpv-youtube", address = "0x1" })\n'
            'handlers["window.open"]({ class = "Alacritty", address = "0x99" })\n'
            'handlers["window.open"]({ class = "dk.allandehn.mpv-youtube", address = "0x2" })\n'
            'handlers["window.open"]({ class = "dk.allandehn.mpv-youtube", address = "0x3" })\n'
            '-- Close middle window (slot 1 -> next free slot should become 1)\n'
            'handlers["window.destroy"]({ address = "0x2" })\n'
            '-- Re-open fills slot 1 -> next free slot becomes 3\n'
            'handlers["window.open"]({ class = "dk.allandehn.mpv-youtube", address = "0x4" })\n'
            '-- Close all remaining -> resets to slot 0\n'
            'handlers["window.destroy"]({ address = "0x1" })\n'
            'handlers["window.destroy"]({ address = "0x3" })\n'
            'handlers["window.destroy"]({ address = "0x4" })\n'
            'print("O_CALLS=" .. o_calls)\n'
            'for i, m in ipairs(moves) do print(i .. ":" .. m) end\n'
        )
        res = subprocess.run([lua_bin, "-e", harness], capture_output=True, text=True, check=True)
        lines = res.stdout.strip().splitlines()
        self.assertEqual(lines[0], "O_CALLS=1")
        expected_offsets = [0, 32, 64, 96, 32, 96, 0, 0, 0]
        expected_lines = [
            f"{i}:(monitor_w-1280)/2+({off}) (monitor_h-720)/2+({off})"
            for i, off in enumerate(expected_offsets, start=1)
        ]
        self.assertEqual(lines[1:], expected_lines)

        # 4. Reload with 2 existing omatube windows starts at slot 2 (+64)
        reload_harness = (
            "local last_move = nil\n"
            "o = { window = function(_, r) last_move = r.move end }\n"
            "hl = {\n"
            '  get_windows = function() return { { class = "dk.allandehn.mpv-youtube", address = "0xa" }, { class = "dk.allandehn.mpv-youtube", address = "0xb" } } end,\n'
            "  on = function() end,\n"
            "  window_rule = function(r) last_move = r.move end,\n"
            "}\n"
            + rule_lua
            + "\nprint(last_move)\n"
        )
        res_reload = subprocess.run([lua_bin, "-e", reload_harness], capture_output=True, text=True, check=True)
        self.assertEqual(res_reload.stdout.strip(), "(monitor_w-1280)/2+(64) (monitor_h-720)/2+(64)")

    def test_youtube_player_client_config_and_cli_override(self):
        yt_url = "https://youtu.be/UIcS6PxnDnQ"
        vimeo_url = "https://vimeo.com/123456"

        with tempfile.TemporaryDirectory() as tmp:
            home = pathlib.Path(tmp)
            env = os.environ.copy()
            env["HOME"] = tmp
            env["XDG_RUNTIME_DIR"] = tmp

            # Default config (empty player_client) omits extractor-args
            res_default = subprocess.run(
                [str(OMATUBE_BIN), "--dry-run", yt_url],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertNotIn("extractor-args=youtube:player_client=", res_default.stdout)

            # Config player_client applies to YouTube URLs only and normalizes spaces
            cfg_file = home / ".config/omatube/config.toml"
            cfg_file.parent.mkdir(parents=True, exist_ok=True)
            cfg_file.write_text('[playback]\nplayer_client = "visionos, tv_simply"\n', encoding="utf-8")

            res_cfg = subprocess.run(
                [str(OMATUBE_BIN), "--dry-run", yt_url],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertIn("--ytdl-raw-options-append=extractor-args=youtube:player_client=visionos,tv_simply", res_cfg.stdout)

            res_vimeo = subprocess.run(
                [str(OMATUBE_BIN), "--dry-run", vimeo_url],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertNotIn("extractor-args=youtube:player_client=", res_vimeo.stdout)

            # CLI --player-client overrides config (both space and = forms)
            res_cli = subprocess.run(
                [str(OMATUBE_BIN), "--dry-run", "--player-client", "visionos", yt_url],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertIn("--ytdl-raw-options-append=extractor-args=youtube:player_client=visionos", res_cli.stdout)

            res_cli_eq = subprocess.run(
                [str(OMATUBE_BIN), "--dry-run", "--player-client=android_vr", yt_url],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertIn("--ytdl-raw-options-append=extractor-args=youtube:player_client=android_vr", res_cli_eq.stdout)

            # CLI --player-client default bypasses config override
            res_reset = subprocess.run(
                [str(OMATUBE_BIN), "--dry-run", "--player-client", "default", yt_url],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertNotIn("extractor-args=youtube:player_client=", res_reset.stdout)

            # Missing value exits cleanly with status 2
            res_missing = subprocess.run(
                [str(OMATUBE_BIN), "--player-client"],
                capture_output=True, text=True, env=env, check=False,
            )
            self.assertEqual(res_missing.returncode, 2)
            self.assertIn("--player-client requires a value", res_missing.stderr)

    def test_sync_gnome_keyring_prefers_matching_application(self):
        sync_mod = load_sync_module()

        class FakeItem:
            def __init__(self, label, attrs, secret):
                self._label = label
                self._attrs = attrs
                self._secret = secret

            def get_label(self):
                return self._label

            def get_attributes(self):
                return self._attrs

            def get_secret(self):
                return self._secret

        electron_item = FakeItem("Chromium Safe Storage", {"application": "t3code"}, b"wrong-key")
        chromium_item = FakeItem("Chromium Safe Storage", {"application": "chromium"}, b"right-key")
        other_item = FakeItem("Brave Safe Storage", {"application": "brave"}, b"brave-key")

        picked = sync_mod.select_gnome_keyring_item([electron_item, other_item, chromium_item], "Chromium")
        self.assertIs(picked, chromium_item)

        # Substring / missing-app fallback still works (e.g. google-chrome)
        google_chrome = FakeItem("Chrome Safe Storage", {"application": "google-chrome"}, b"gc-key")
        self.assertIs(sync_mod.select_gnome_keyring_item([electron_item, google_chrome], "Chrome"), google_chrome)

        # Label-only fallback when no application attr matches
        self.assertIs(sync_mod.select_gnome_keyring_item([electron_item], "Chromium"), electron_item)
        self.assertIsNone(sync_mod.select_gnome_keyring_item([other_item], "Chromium"))

        # search_items bypasses broken get_all_items() ghost-item crashes
        class GhostCollection:
            def search_items(self, attrs):
                assert attrs == {"xdg:schema": "chrome_libsecret_os_crypt_password_v2"}
                return [chromium_item]

            def get_all_items(self):
                raise RuntimeError("Item does not exist!")

        self.assertEqual(sync_mod.collect_gnome_keyring_items(GhostCollection()), [chromium_item])

        # Smart sync error diagnosis
        self.assertIn(
            "Log out and back in".lower(),
            sync_mod.diagnose_sync_error(RuntimeError("ERROR: Item does not exist!"), "chrome").lower(),
        )
        self.assertIn(
            'browser = "auto"',
            sync_mod.diagnose_sync_error(RuntimeError("could not find chromium cookies database"), "chromium"),
        )

    def test_auto_browser_detection_and_firefox_keyring(self):
        yt_url = "https://youtu.be/UIcS6PxnDnQ"
        with tempfile.TemporaryDirectory() as tmp:
            home = pathlib.Path(tmp)
            stub_bin = home / "stub-bin"
            stub_bin.mkdir(parents=True, exist_ok=True)
            omarchy_stub = stub_bin / "omarchy-cmd-default-browser"

            base_env = os.environ.copy()
            base_env["HOME"] = tmp
            base_env["XDG_RUNTIME_DIR"] = tmp
            base_env["PATH"] = f"{stub_bin}:{base_env.get('PATH', '')}"

            cases = [
                ("google-chrome.desktop", "chrome+gnomekeyring", "chrome"),
                ("chromium.desktop", "chromium+gnomekeyring", "chromium"),
                ("brave-browser.desktop", "brave+gnomekeyring", "brave"),
                ("firefox.desktop", "firefox", "firefox"),
            ]
            for desktop_id, expected_cookie, expected_browser in cases:
                with self.subTest(desktop_id=desktop_id):
                    omarchy_stub.write_text(f"#!/bin/sh\necho {desktop_id}\n", encoding="utf-8")
                    omarchy_stub.chmod(0o755)
                    res = subprocess.run(
                        [str(OMATUBE_BIN), "--dry-run", yt_url],
                        capture_output=True, text=True, env=base_env, check=True,
                    )
                    self.assertIn(f"--ytdl-raw-options-append=cookies-from-browser={expected_cookie}", res.stdout)
                    self.assertIn(f"--script-opts-append=omatube-browser={expected_browser}", res.stdout)

            # Explicit browser in config overrides auto-detection
            omarchy_stub.write_text("#!/bin/sh\necho google-chrome.desktop\n", encoding="utf-8")
            omarchy_stub.chmod(0o755)
            cfg_file = home / ".config/omatube/config.toml"
            cfg_file.parent.mkdir(parents=True, exist_ok=True)
            cfg_file.write_text('[playback]\nbrowser = "chromium"\n', encoding="utf-8")
            res_explicit = subprocess.run(
                [str(OMATUBE_BIN), "--dry-run", yt_url],
                capture_output=True, text=True, env=base_env, check=True,
            )
            self.assertIn("--ytdl-raw-options-append=cookies-from-browser=chromium+gnomekeyring", res_explicit.stdout)
            cfg_file.unlink()

            # Profile-directory fallback when browser command returns unknown desktop
            omarchy_stub.write_text("#!/bin/sh\necho ladybird.desktop\n", encoding="utf-8")
            xdg_stub = stub_bin / "xdg-settings"
            xdg_stub.write_text("#!/bin/sh\necho omarchy-browser.desktop\n", encoding="utf-8")
            xdg_stub.chmod(0o755)
            (home / ".config/google-chrome").mkdir(parents=True, exist_ok=True)
            res_profile = subprocess.run(
                [str(OMATUBE_BIN), "--dry-run", yt_url],
                capture_output=True, text=True, env=base_env, check=True,
            )
            self.assertIn("--ytdl-raw-options-append=cookies-from-browser=chrome+gnomekeyring", res_profile.stdout)

    def test_lua_smart_playback_error_notifications(self):
        if not shutil.which("mpv"):
            self.skipTest("mpv not installed")

        with tempfile.TemporaryDirectory() as tmp:
            tmp_path = pathlib.Path(tmp)
            bin_dir, record_file = make_notify_stub(tmp_path)
            env = os.environ.copy()
            env["HOME"] = tmp
            env["PATH"] = f"{bin_dir}:{env.get('PATH', '')}"

            cases = [
                (
                    "[1.0][e][ytdl_hook] ERROR: Item does not exist!\n",
                    "Omatube: keyring error",
                    "stale item",
                ),
                (
                    "[1.0][e][ytdl_hook] ERROR: could not find chromium cookies database in /home/u/.config/chromium\n",
                    "Omatube: browser cookies not found",
                    'browser = "auto"',
                ),
                (
                    "[1.0][e][ffmpeg] https: HTTP error 403 Forbidden\n",
                    "Omatube: YouTube returned 403",
                    "player_client",
                ),
                (
                    "[1.0][e][ytdl_hook] ERROR: [youtube] abc: Sign in to confirm you're not a bot.\n",
                    "Omatube: YouTube sign-in required",
                    "Sign in to YouTube in chromium",
                ),
                (
                    "[1.0][e][ytdl_hook] ERROR: [twitter] 2130674609909616844: NSFW tweet requires authentication. Use --cookies-from-browser or --cookies for the authentication.\n",
                    "Omatube: X sign-in required",
                    "x_cookies = true",
                ),
                (
                    "[1.0][e][ytdl_hook] ERROR: [twitter] 2130674609909616844: HTTP Error 403: Forbidden\n",
                    "Omatube: X returned 403",
                    "x_cookies = true",
                ),
                (
                    "[1.0][e][ytdl_hook] ERROR: [twitter] 2130674609909616844: login page redirect unavailable\n",
                    "Omatube playback failed",
                    "login page redirect unavailable",
                ),
                (
                    "[1.0][e][ytdl_hook] ERROR: [youtube] abc: Requested format is not available.\n",
                    "Omatube: no playable format",
                    "player_client",
                ),
                (
                    "[1.0][e][ytdl_hook] ERROR: Unsupported URL: https://chromewebstore.google.com/detail/foo\n",
                    "Omatube: unsupported URL",
                    "supported video URL",
                ),
                (
                    "[1.0][e][ytdl_hook] ERROR: [youtube] UIcS6PxnDnQ: Private video.\n",
                    "Omatube playback failed",
                    "Private video.",
                ),
            ]

            for idx, (log_content, expected_headline, expected_snippet) in enumerate(cases):
                with self.subTest(expected_headline=expected_headline):
                    if record_file.exists():
                        record_file.unlink()
                    fake_log = tmp_path / f"err-{idx}.log"
                    fake_log.write_text(log_content, encoding="utf-8")
                    subprocess.run(
                        [
                            "mpv", "--no-config", "--vo=null", "--ao=null", "--no-terminal",
                            f"--script={LUA_SCRIPT}",
                            "--script-opts-append=omatube-active=yes",
                            f"--script-opts-append=omatube-log_file={fake_log}",
                            "--script-opts-append=omatube-browser=chromium",
                            "--script-opts-append=omatube-notifications=no",
                            str(tmp_path / "missing.mp4"),
                        ],
                        env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, check=False,
                    )
                    calls = read_notify_calls(record_file, wait_for=1)
                    self.assertEqual(len(calls), 1)
                    self.assertIn(expected_headline, calls[0])
                    self.assertTrue(any(expected_snippet in arg for arg in calls[0]), calls[0])

            # Also verify live in-memory log-message capture (no pre-seeded log file on disk)
            if record_file.exists():
                record_file.unlink()
            emit_lua = tmp_path / "emit_err.lua"
            emit_lua.write_text(
                'mp.register_event("start-file", function() mp.msg.error("ERROR: Item does not exist!") end)\n',
                encoding="utf-8",
            )
            subprocess.run(
                [
                    "mpv", "--no-config", "--vo=null", "--ao=null", "--no-terminal",
                    f"--script={LUA_SCRIPT}", f"--script={emit_lua}",
                    "--script-opts-append=omatube-active=yes",
                    "--script-opts-append=omatube-notifications=no",
                    str(tmp_path / "missing.mp4"),
                ],
                env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, check=False,
            )
            calls = read_notify_calls(record_file, wait_for=1)
            self.assertEqual(len(calls), 1)
            self.assertIn("Omatube: keyring error", calls[0])

    def test_release_load_github_key(self):
        script_text = RELEASE_SCRIPT.read_text(encoding="utf-8")
        subprocess.run(["bash", "-n", str(RELEASE_SCRIPT)], check=True, capture_output=True)
        if shutil.which("shellcheck"):
            subprocess.run(["shellcheck", str(RELEASE_SCRIPT)], check=True, capture_output=True)

        # Verify load_github_key runs once unconditionally before Preflight (including --dry-run)
        load_pos = script_text.index("\nload_github_key\n")
        preflight_pos = script_text.index('\nstep "Preflight"\n')
        self.assertLess(load_pos, preflight_pos)

        with tempfile.TemporaryDirectory() as tmp:
            home = pathlib.Path(tmp)
            key_path = home / "test_ed25519"
            pub_path = home / "test_ed25519.pub"
            key_path.write_text("DUMMY PRIVATE KEY\n", encoding="utf-8")
            pub_path.write_text("ssh-ed25519 AAAATEST test@host\n", encoding="utf-8")

            stub_bin = home / "stub-bin"
            stub_bin.mkdir(parents=True, exist_ok=True)
            calls_log = home / "ssh-add-calls.jsonl"
            keygen_log = home / "ssh-keygen-calls.jsonl"

            ssh_keygen_stub = stub_bin / "ssh-keygen"
            ssh_keygen_stub.write_text(
                "#!/usr/bin/python3\n"
                "import json, pathlib, sys\n"
                f"log = pathlib.Path({str(keygen_log)!r})\n"
                "with log.open('a', encoding='utf-8') as f:\n"
                "    f.write(json.dumps(sys.argv[1:]) + '\\n')\n"
                "print('256 SHA256:TESTKEYFP test@host (ED25519)')\n",
                encoding="utf-8",
            )
            ssh_keygen_stub.chmod(0o755)

            ssh_add_stub = stub_bin / "ssh-add"
            ssh_add_stub.write_text(
                "#!/usr/bin/python3\n"
                "import json, os, pathlib, sys\n"
                f"log = pathlib.Path({str(calls_log)!r})\n"
                "with log.open('a', encoding='utf-8') as f:\n"
                "    f.write(json.dumps(sys.argv[1:]) + '\\n')\n"
                "if sys.argv[1:] == ['-l']:\n"
                "    out = os.environ.get('STUB_AGENT_OUT', '')\n"
                "    if out:\n"
                "        print(out)\n"
                "    raise SystemExit(int(os.environ.get('STUB_AGENT_RC', '0')))\n"
                "raise SystemExit(int(os.environ.get('STUB_ADD_RC', '0')))\n",
                encoding="utf-8",
            )
            ssh_add_stub.chmod(0o755)

            def run_load(
                *,
                sock: str = "/tmp/fake-agent.sock",
                agent_rc: int = 0,
                agent_out: str = "",
                add_rc: int = 0,
                key_override: str | None = None,
                existing_git_ssh: str | None = None,
            ):
                for p in (calls_log, keygen_log):
                    if p.exists():
                        p.unlink()
                env = os.environ.copy()
                env["HOME"] = tmp
                env["PATH"] = f"{stub_bin}:{env.get('PATH', '')}"
                if sock:
                    env["SSH_AUTH_SOCK"] = sock
                else:
                    env.pop("SSH_AUTH_SOCK", None)
                env["STUB_AGENT_RC"] = str(agent_rc)
                env["STUB_AGENT_OUT"] = agent_out
                env["STUB_ADD_RC"] = str(add_rc)
                env["OMATUBE_RELEASE_SSH_KEY"] = key_override or str(key_path)
                if existing_git_ssh is not None:
                    env["GIT_SSH_COMMAND"] = existing_git_ssh
                else:
                    env.pop("GIT_SSH_COMMAND", None)

                cmd = (
                    "set -euo pipefail\n"
                    f"source {shlex.quote(str(RELEASE_SCRIPT))}\n"
                    "load_github_key\n"
                    'printf "GIT_SSH=%s\\n" "${GIT_SSH_COMMAND:-}"\n'
                )
                res = subprocess.run(["bash", "-c", cmd], capture_output=True, text=True, env=env, check=True)
                lines = res.stdout.splitlines()
                git_ssh = lines[-1].split("GIT_SSH=", 1)[1] if lines and lines[-1].startswith("GIT_SSH=") else ""
                stdout = "\n".join(lines[:-1])
                calls = (
                    [json.loads(line) for line in calls_log.read_text(encoding="utf-8").splitlines()]
                    if calls_log.exists()
                    else []
                )
                kg_calls = (
                    [json.loads(line) for line in keygen_log.read_text(encoding="utf-8").splitlines()]
                    if keygen_log.exists()
                    else []
                )
                return stdout, git_ssh, calls, kg_calls

            # 1. Empty SSH_AUTH_SOCK -> silent return, no ssh-add calls, no GIT_SSH_COMMAND
            stdout, git_ssh, calls, _ = run_load(sock="")
            self.assertEqual(stdout, "")
            self.assertEqual(calls, [])
            self.assertEqual(git_ssh, "")

            # 2. ssh-add -l exits 2 (agent unreachable) -> silent return, no add, no GIT_SSH_COMMAND
            stdout, git_ssh, calls, _ = run_load(agent_rc=2)
            self.assertEqual(stdout, "")
            self.assertEqual(calls, [["-l"]])
            self.assertEqual(git_ssh, "")

            # 3. Missing key file -> prints note, skips add, no GIT_SSH_COMMAND
            stdout, git_ssh, calls, _ = run_load(agent_rc=1, key_override=str(home / "missing_key"))
            self.assertIn("ssh key not found", stdout)
            self.assertEqual(calls, [["-l"]])
            self.assertEqual(git_ssh, "")

            # 4. Agent reachable, empty (exit 1) -> adds for 10m and exports GIT_SSH_COMMAND
            stdout, git_ssh, calls, kg_calls = run_load(agent_rc=1)
            self.assertEqual(calls, [["-l"], ["-l"], ["-t", "10m", str(key_path)]])
            self.assertEqual(kg_calls, [["-lf", str(pub_path)]])
            self.assertEqual(git_ssh, "ssh -o IdentityAgent=/tmp/fake-agent.sock")

            # 5. Key already loaded -> prints "already in the ssh-agent", skips add, exports GIT_SSH_COMMAND
            stdout, git_ssh, calls, _ = run_load(agent_rc=0, agent_out="256 SHA256:TESTKEYFP other (ED25519)")
            self.assertIn("already in the ssh-agent", stdout)
            self.assertEqual(calls, [["-l"], ["-l"]])
            self.assertEqual(git_ssh, "ssh -o IdentityAgent=/tmp/fake-agent.sock")

            # 6. Preserves caller's existing GIT_SSH_COMMAND
            _, git_ssh, _, _ = run_load(
                agent_rc=0,
                agent_out="256 SHA256:TESTKEYFP other (ED25519)",
                existing_git_ssh="ssh -i /custom/key",
            )
            self.assertEqual(git_ssh, "ssh -i /custom/key")

            # 7. Failed ssh-add prints note, continues (exit 0), does not export GIT_SSH_COMMAND
            stdout, git_ssh, calls, _ = run_load(agent_rc=1, add_rc=1)
            self.assertIn("failed", stdout)
            self.assertEqual(calls, [["-l"], ["-l"], ["-t", "10m", str(key_path)]])
            self.assertEqual(git_ssh, "")

            # 8. Missing .pub file -> never calls ssh-keygen on private key, runs ssh-add -t 10m
            pub_path.unlink()
            stdout, git_ssh, calls, kg_calls = run_load(agent_rc=1)
            self.assertEqual(kg_calls, [])
            self.assertEqual(calls, [["-l"], ["-t", "10m", str(key_path)]])
            self.assertEqual(git_ssh, "ssh -o IdentityAgent=/tmp/fake-agent.sock")

    def test_x_url_canonicalization_cookies_and_resume(self):
        resumable_cases = [
            (
                "https://x.com/MattWalshBlog/status/2130674609909616844/video/1",
                "https://x.com/mattwalshblog/status/2130674609909616844",
            ),
            (
                "https://x.com/MattWalshBlog/status/2130674609909616844/video/2?s=20&t=abc123",
                "https://x.com/mattwalshblog/status/2130674609909616844/video/2",
            ),
            (
                "https://twitter.com/User/statuses/1234567890?s=46&t=xyz",
                "https://x.com/user/status/1234567890",
            ),
            (
                "https://mobile.twitter.com/i/web/status/1234567890?s=20",
                "https://x.com/i/status/1234567890",
            ),
            (
                "https://vxtwitter.com/User/status/1234567890/video/1",
                "https://x.com/user/status/1234567890",
            ),
            (
                "https://fxtwitter.com/User/status/1234567890",
                "https://x.com/user/status/1234567890",
            ),
            (
                "https://fixupx.com/User/status/1234567890",
                "https://x.com/user/status/1234567890",
            ),
            (
                "https://x.com/i/broadcasts/1OyKAWmXYZ?s=20",
                "https://x.com/i/broadcasts/1OyKAWmXYZ",
            ),
            # Non-ASCII superscript digit in /video/ must not raise ValueError
            (
                "https://x.com/User/status/1234567890/video/²",
                "https://x.com/user/status/1234567890",
            ),
        ]

        with tempfile.TemporaryDirectory() as tmp:
            home = pathlib.Path(tmp)
            env = os.environ.copy()
            env["HOME"] = tmp
            env["XDG_RUNTIME_DIR"] = tmp

            for raw, expected in resumable_cases:
                with self.subTest(raw=raw):
                    res = subprocess.run(
                        [str(OMATUBE_BIN), "--dry-run", raw],
                        capture_output=True, text=True, env=env, check=True,
                    )
                    tokens = shlex.split(res.stdout.strip())
                    self.assertEqual(tokens[-1], expected)
                    self.assertIn(f"--script-opts-append=omatube-history_url={expected}", tokens)

            # Spaces strip tracking params but are not saved as resumable; non-video X URLs and non-ASCII IDs are not resumable
            res_space = subprocess.run(
                [str(OMATUBE_BIN), "--dry-run", "https://x.com/i/spaces/1abcXYZ?s=20&t=foo"],
                capture_output=True, text=True, env=env, check=True,
            )
            space_tokens = shlex.split(res_space.stdout.strip())
            self.assertEqual(space_tokens[-1], "https://x.com/i/spaces/1abcXYZ")
            self.assertFalse(any(t.startswith("--script-opts-append=omatube-history_url=") for t in space_tokens))

            for non_resumable in (
                "https://x.com/home",
                "https://x.com/MattWalshBlog",
                "https://x.com/i/spaces/1abcXYZ",
                "https://x.com/User/status/١٢٣",
            ):
                with self.subTest(non_resumable=non_resumable):
                    res_nr = subprocess.run(
                        [str(OMATUBE_BIN), "--dry-run", non_resumable],
                        capture_output=True, text=True, env=env, check=True,
                    )
                    self.assertNotIn("omatube-history_url=", res_nr.stdout)

            cfg_file = home / ".config/omatube/config.toml"
            cfg_file.parent.mkdir(parents=True, exist_ok=True)
            cfg_file.write_text(
                '[playback]\nuse_cookies = true\nbrowser = "chrome"\nplayer_client = "visionos"\n',
                encoding="utf-8",
            )

            # Default x_cookies = false omits cookies on X URLs while keeping YouTube cookies enabled
            res_x_default = subprocess.run(
                [str(OMATUBE_BIN), "--dry-run", "https://x.com/MattWalshBlog/status/2130674609909616844/video/1?s=20"],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertNotIn("cookies-from-browser", res_x_default.stdout)
            self.assertNotIn("extractor-args=youtube:player_client=", res_x_default.stdout)
            self.assertIn("https://x.com/mattwalshblog/status/2130674609909616844", res_x_default.stdout)
            self.assertNotIn("?s=20", res_x_default.stdout)

            res_yt_still_on = subprocess.run(
                [str(OMATUBE_BIN), "--dry-run", "https://youtu.be/UIcS6PxnDnQ"],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertIn("--ytdl-raw-options-append=cookies-from-browser=chrome+gnomekeyring", res_yt_still_on.stdout)

            # x_cookies = true enables cookies on X URLs (even if use_cookies = false), never YouTube player_client
            cfg_file.write_text(
                '[playback]\nuse_cookies = false\nx_cookies = true\nbrowser = "chrome"\nplayer_client = "visionos"\n',
                encoding="utf-8",
            )
            res_x_cookies = subprocess.run(
                [str(OMATUBE_BIN), "--dry-run", "https://x.com/MattWalshBlog/status/2130674609909616844/video/1"],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertIn("--ytdl-raw-options-append=cookies-from-browser=chrome+gnomekeyring", res_x_cookies.stdout)
            self.assertNotIn("extractor-args=youtube:player_client=", res_x_cookies.stdout)

            # --resume-last works for saved X URLs (respecting x_cookies)
            state_dir = home / ".local/state/mpv"
            state_dir.mkdir(parents=True, exist_ok=True)
            (state_dir / "last-youtube-url").write_text(
                "https://x.com/mattwalshblog/status/2130674609909616844\n",
                encoding="utf-8",
            )
            res_resume = subprocess.run(
                [str(OMATUBE_BIN), "--dry-run", "--resume-last"],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertIn("--ytdl-raw-options-append=cookies-from-browser=chrome+gnomekeyring", res_resume.stdout)
            self.assertIn("https://x.com/mattwalshblog/status/2130674609909616844", res_resume.stdout)

    def test_lua_records_history_dedup_and_limit(self):
        if not shutil.which("mpv") or not shutil.which("ffmpeg"):
            self.skipTest("mpv or ffmpeg not installed")

        with tempfile.TemporaryDirectory() as tmp:
            tmp_path = pathlib.Path(tmp)
            bin_dir, _ = make_notify_stub(tmp_path)
            vid = tmp_path / "podcast.mkv"
            subprocess.run(
                [
                    "ffmpeg", "-y", "-f", "lavfi", "-i", "color=c=black:s=16x16:r=1:d=5464",
                    "-c:v", "libx264", "-preset", "ultrafast", "-g", "10", str(vid),
                ],
                stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, check=True,
            )
            quit_lua = tmp_path / "quit_soon.lua"
            quit_lua.write_text(
                'mp.register_event("playback-restart", function() mp.add_timeout(0.05, function() mp.command("quit") end) end)\n',
                encoding="utf-8",
            )

            env = os.environ.copy()
            env["HOME"] = tmp
            env["XDG_RUNTIME_DIR"] = tmp
            env["PATH"] = f"{bin_dir}:{env.get('PATH', '')}"

            def run_mpv(history_url: str, start: int = 0, limit: int = 2, active: bool = True):
                cmd = [
                    "mpv", "--no-config", "--vo=null", "--ao=null", "--no-terminal",
                    f"--script={LUA_SCRIPT}", f"--script={quit_lua}",
                    "--script-opts-append=omatube-notifications=no",
                    f"--script-opts-append=omatube-history_limit={limit}",
                ]
                if active:
                    cmd.append("--script-opts-append=omatube-active=yes")
                if history_url:
                    cmd.append(f"--script-opts-append=omatube-history_url={history_url}")
                if start > 0:
                    cmd.append(f"--start={start}")
                cmd.append(str(vid))
                subprocess.run(cmd, env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, check=False)

            hist_file = tmp_path / ".local/state/mpv/omatube-history.json"
            x_url = "https://x.com/mattwalshblog/status/2130674609909616844"
            yt_url1 = "https://www.youtube.com/watch?v=UIcS6PxnDnQ"
            yt_url2 = "https://www.youtube.com/watch?v=dQw4w9WgXcQ"

            # 1. Non-omatube mpv does not write history
            run_mpv(x_url, start=768, active=False)
            self.assertFalse(hist_file.exists())

            # 2. history_limit = 0 disables recording
            run_mpv(x_url, start=768, limit=0)
            self.assertFalse(hist_file.exists())

            # 3. Record X video at 768s
            run_mpv(x_url, start=768, limit=2)
            entries = json.loads(hist_file.read_text(encoding="utf-8"))
            self.assertEqual(len(entries), 1)
            self.assertEqual(entries[0]["url"], x_url)
            self.assertEqual(entries[0]["source"], "x")
            self.assertAlmostEqual(entries[0]["pos"], 768.0, delta=2.0)
            self.assertAlmostEqual(entries[0]["duration"], 5464.0, delta=2.0)
            self.assertFalse(entries[0]["finished"])

            # 4. Second video prepends; re-playing first deduplicates and moves to top
            run_mpv(yt_url1, start=120, limit=2)
            run_mpv(x_url, start=900, limit=2)
            entries = json.loads(hist_file.read_text(encoding="utf-8"))
            self.assertEqual([e["url"] for e in entries], [x_url, yt_url1])
            self.assertAlmostEqual(entries[0]["pos"], 900.0, delta=2.0)

            # 5. Third video trims to history_limit = 2
            run_mpv(yt_url2, start=0, limit=2)
            entries = json.loads(hist_file.read_text(encoding="utf-8"))
            self.assertEqual([e["url"] for e in entries], [yt_url2, x_url])

    def test_history_picker_formatting_watch_later_and_launch(self):
        yt_url = "https://www.youtube.com/watch?v=UIcS6PxnDnQ"
        x_url = "https://x.com/mattwalshblog/status/2130674609909616844"
        watched_url = "https://www.youtube.com/watch?v=dQw4w9WgXcQ"

        with tempfile.TemporaryDirectory() as tmp:
            home = pathlib.Path(tmp)
            stub_bin, notify_log = make_notify_stub(home)
            select_log = home / "select-stdin.txt"

            env = os.environ.copy()
            env["HOME"] = tmp
            env["XDG_CONFIG_HOME"] = str(home / ".config")
            env["XDG_STATE_HOME"] = str(home / ".local" / "state")
            env["XDG_DATA_HOME"] = str(home / ".local" / "share")
            env["XDG_RUNTIME_DIR"] = tmp
            env["PATH"] = f"{stub_bin}:{env.get('PATH', '')}"

            # 1. Empty history -> IGNORED
            res_empty = subprocess.run(
                [str(OMATUBE_BIN), "--history", "--print"],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertIn("IGNORED: No playback history found", res_empty.stdout)

            # 2. Day-1 seed from last-youtube-url when history file doesn't exist yet
            state_dir = home / ".local/state/mpv"
            state_dir.mkdir(parents=True, exist_ok=True)
            (state_dir / "last-youtube-url").write_text(yt_url + "\n", encoding="utf-8")
            res_seed = subprocess.run(
                [str(OMATUBE_BIN), "--history", "--print"],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertIn(yt_url, res_seed.stdout)

            # 3. Populate history + live watch_later override for X video
            now = int(time.time())
            history = [
                {
                    "url": yt_url,
                    "title": "Linux Window Managers Deep Dive",
                    "pos": 768.0,
                    "duration": 5464.0,
                    "finished": False,
                    "played_at": now - 7200,
                    "source": "youtube",
                },
                {
                    "url": x_url,
                    "title": "Long X Podcast",
                    "pos": 60.0,
                    "duration": 3600.0,
                    "finished": False,
                    "played_at": now - 86400,
                    "source": "x",
                },
                {
                    "url": watched_url,
                    "title": "Finished Video",
                    "pos": 840.0,
                    "duration": 840.0,
                    "finished": True,
                    "played_at": now - 3 * 86400,
                    "source": "youtube",
                },
            ]
            (state_dir / "omatube-history.json").write_text(json.dumps(history), encoding="utf-8")
            wl_dir = state_dir / "watch_later"
            wl_dir.mkdir(parents=True, exist_ok=True)
            x_digest = hashlib.md5(x_url.encode("utf-8")).hexdigest().upper()
            (wl_dir / x_digest).write_text("start=1458.0\n", encoding="utf-8")

            res_print = subprocess.run(
                [str(OMATUBE_BIN), "--history", "--print"],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertIn("Linux Window Managers Deep Dive — 12m 48s (1h 18m left) · 2h ago", res_print.stdout)
            # Live watch_later (1458s = 24m 18s) overrides stale 60s in JSON
            self.assertIn("Long X Podcast — 24m 18s (35m left) · Yesterday", res_print.stdout)
            self.assertIn("Finished Video — Watched · 14m · 3d ago", res_print.stdout)

            # 4. Duplicate (label, subtext) disambiguation
            dups = [
                {"url": yt_url, "title": "Same Title", "pos": 0, "duration": 600, "finished": False, "played_at": now, "source": "youtube"},
                {"url": watched_url, "title": "Same Title", "pos": 0, "duration": 600, "finished": False, "played_at": now, "source": "youtube"},
            ]
            (state_dir / "omatube-history.json").write_text(json.dumps(dups), encoding="utf-8")
            dup_res = subprocess.run(
                [str(OMATUBE_BIN), "--history", "--print"],
                capture_output=True, text=True, env=env, check=True,
            )
            dup_lines = dup_res.stdout.strip().splitlines()
            self.assertEqual(len(dup_lines), 2)
            self.assertNotEqual(dup_lines[0], dup_lines[1])
            self.assertIn("UIcS6PxnDnQ", dup_lines[0])
            self.assertIn("dQw4w9WgXcQ", dup_lines[1])
            (state_dir / "omatube-history.json").write_text(json.dumps(history), encoding="utf-8")

            # 5. Stub omarchy-menu-select picking rows (watch_later resume, fallback --start, watched replay, cancel, remove)
            menu_stub = stub_bin / "omarchy-menu-select"
            menu_stub.write_text(
                "#!/usr/bin/python3\n"
                "import json, os, pathlib, sys\n"
                "data = sys.stdin.read()\n"
                f"pathlib.Path({str(select_log)!r}).write_text(data, encoding='utf-8')\n"
                "lines = data.splitlines()\n"
                "if '--multiple' in sys.argv[1:]:\n"
                "    raw = os.environ.get('PICK_MULTI', '')\n"
                "    if not raw:\n"
                "        raise SystemExit(1)\n"
                "    out = []\n"
                "    for idx in (int(x) for x in raw.split(',')):\n"
                "        parts = lines[idx].split('\\t')\n"
                "        out.append(f'{parts[1]}\\t{parts[2]}')\n"
                "    print(json.dumps(out))\n"
                "    raise SystemExit(0)\n"
                "idx = int(os.environ.get('PICK_INDEX', '-1'))\n"
                "if idx < 0:\n"
                "    raise SystemExit(1)\n"
                "parts = lines[idx].split('\\t')\n"
                "print(f'{parts[1]}\\t{parts[2]}')\n",
                encoding="utf-8",
            )
            menu_stub.chmod(0o755)

            # Pick index 0 (YouTube in-progress WITHOUT watch_later -> fallback --start=768, NO started_at=yes)
            env["PICK_INDEX"] = "0"
            res_pick0 = subprocess.run(
                [str(OMATUBE_BIN), "--history", "--dry-run"],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertIn(yt_url, res_pick0.stdout)
            self.assertIn("--start=768", res_pick0.stdout)
            self.assertNotIn("omatube-started_at=yes", res_pick0.stdout)
            self.assertIn(f"--script-opts-append=omatube-history_url={yt_url}", res_pick0.stdout)
            # Confirm 3-column glyph\tlabel\tsubtext format was piped to omarchy-menu-select
            piped = select_log.read_text(encoding="utf-8").splitlines()
            self.assertEqual(len(piped[0].split("\t")), 3)

            # Pick index 1 (X video WITH watch_later -> relies on watch_later, NO --start)
            env["PICK_INDEX"] = "1"
            res_pick1 = subprocess.run(
                [str(OMATUBE_BIN), "--history", "--dry-run"],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertIn(x_url, res_pick1.stdout)
            self.assertNotIn("--start=", res_pick1.stdout)

            # Pick index 2 (Watched video -> replays fresh, NO --start)
            env["PICK_INDEX"] = "2"
            res_pick2 = subprocess.run(
                [str(OMATUBE_BIN), "--history", "--dry-run"],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertIn(watched_url, res_pick2.stdout)
            self.assertNotIn("--start=", res_pick2.stdout)

            # Cancel picker -> exits 0 with no output
            env["PICK_INDEX"] = "-1"
            res_cancel = subprocess.run(
                [str(OMATUBE_BIN), "--history", "--dry-run"],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertEqual(res_cancel.stdout.strip(), "")

            # --resume-last opens picker when multiple history items exist (row 0 = most recent)
            env["PICK_INDEX"] = "0"
            res_multi_resume = subprocess.run(
                [str(OMATUBE_BIN), "--resume-last", "--dry-run"],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertIn(yt_url, res_multi_resume.stdout)

            # --resume-last with only 1 history entry skips picker and resumes immediately
            (state_dir / "omatube-history.json").write_text(json.dumps([history[1]]), encoding="utf-8")
            select_log.unlink()
            res_single_resume = subprocess.run(
                [str(OMATUBE_BIN), "--resume-last", "--dry-run"],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertFalse(select_log.exists())
            self.assertIn(x_url, res_single_resume.stdout)
            self.assertNotIn("--start=", res_single_resume.stdout)

            # 6. --dry-run NEVER writes on "Remove from history…" or --history-remove
            hist_file = state_dir / "omatube-history.json"
            last_file = state_dir / "last-youtube-url"
            orig_hist_text = json.dumps(history)
            hist_file.write_text(orig_hist_text, encoding="utf-8")
            last_file.write_text(yt_url + "\n", encoding="utf-8")
            env["PICK_INDEX"] = "3"  # last row = "Remove from history…"
            env["PICK_MULTI"] = "0,1"  # select yt_url and x_url
            res_remove_dry = subprocess.run(
                [str(OMATUBE_BIN), "--history", "--dry-run"],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertIn("DRY RUN: would remove 2 items from history", res_remove_dry.stdout)
            self.assertIn(yt_url, res_remove_dry.stdout)
            self.assertIn(x_url, res_remove_dry.stdout)
            self.assertEqual(hist_file.read_text(encoding="utf-8"), orig_hist_text)
            self.assertEqual(last_file.read_text(encoding="utf-8").strip(), yt_url)
            self.assertEqual(read_notify_calls(notify_log), [])

            res_remove_cli_dry = subprocess.run(
                [str(OMATUBE_BIN), "--history-remove", "--dry-run"],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertIn("DRY RUN: would remove 2 items from history", res_remove_cli_dry.stdout)
            self.assertEqual(hist_file.read_text(encoding="utf-8"), orig_hist_text)
            self.assertEqual(last_file.read_text(encoding="utf-8").strip(), yt_url)

            # 7. Real (non-dry-run) removal via "Remove from history…" keeps watch_later intact
            res_remove = subprocess.run(
                [str(OMATUBE_BIN), "--history"],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertIn("Removed 2 items from history", res_remove.stdout)
            remaining = json.loads(hist_file.read_text(encoding="utf-8"))
            self.assertEqual([e["url"] for e in remaining], [watched_url])
            # last-youtube-url updated to remaining entry; watch_later for removed x_url untouched!
            self.assertEqual(last_file.read_text(encoding="utf-8").strip(), watched_url)
            self.assertTrue((wl_dir / x_digest).is_file())
            self.assertIn("start=1458.0", (wl_dir / x_digest).read_text(encoding="utf-8"))

            # 8. Real --history-remove removes last remaining entry and clears stale last-youtube-url
            env["PICK_MULTI"] = "0"
            res_remove_last = subprocess.run(
                [str(OMATUBE_BIN), "--history-remove"],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertIn("Removed 1 item from history", res_remove_last.stdout)
            self.assertEqual(json.loads(hist_file.read_text(encoding="utf-8")), [])
            self.assertFalse(last_file.exists())
            self.assertTrue((wl_dir / x_digest).is_file())

    def test_history_clear_and_limit_controls(self):
        yt1 = "https://www.youtube.com/watch?v=UIcS6PxnDnQ"
        yt2 = "https://www.youtube.com/watch?v=dQw4w9WgXcQ"
        x1 = "https://x.com/mattwalshblog/status/2130674609909616844"

        with tempfile.TemporaryDirectory() as tmp:
            home = pathlib.Path(tmp)
            stub_bin, notify_log = make_notify_stub(home)
            state_dir = home / ".local/state/mpv"
            state_dir.mkdir(parents=True, exist_ok=True)
            wl_dir = state_dir / "watch_later"
            wl_dir.mkdir(parents=True, exist_ok=True)
            cfg_file = home / ".config/omatube/config.toml"
            cfg_file.parent.mkdir(parents=True, exist_ok=True)

            env = os.environ.copy()
            env["HOME"] = tmp
            env["XDG_CONFIG_HOME"] = str(home / ".config")
            env["XDG_STATE_HOME"] = str(home / ".local" / "state")
            env["XDG_DATA_HOME"] = str(home / ".local" / "share")
            env["XDG_RUNTIME_DIR"] = tmp
            env["PATH"] = f"{stub_bin}:{env.get('PATH', '')}"

            now = int(time.time())
            entries = [
                {"url": yt1, "title": "First Video", "pos": 100.0, "duration": 600.0, "finished": False, "played_at": now - 60, "source": "youtube"},
                {"url": x1, "title": "Second Post", "pos": 200.0, "duration": 600.0, "finished": False, "played_at": now - 120, "source": "x"},
                {"url": yt2, "title": "Third Video", "pos": 300.0, "duration": 600.0, "finished": False, "played_at": now - 180, "source": "youtube"},
            ]
            hist_file = state_dir / "omatube-history.json"
            last_file = state_dir / "last-youtube-url"
            wl_digest = hashlib.md5(yt1.encode("utf-8")).hexdigest().upper()
            wl_file = wl_dir / wl_digest
            hist_file.write_text(json.dumps(entries), encoding="utf-8")
            last_file.write_text(yt2 + "\n", encoding="utf-8")
            wl_file.write_text("start=100.0\n", encoding="utf-8")

            # 1. history_limit is applied on read (2 of 3 entries shown)
            cfg_file.write_text("[playback]\nhistory_limit = 2\n", encoding="utf-8")
            res_lim = subprocess.run(
                [str(OMATUBE_BIN), "--history", "--print"],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertIn("First Video", res_lim.stdout)
            self.assertIn("Second Post", res_lim.stdout)
            self.assertNotIn("Third Video", res_lim.stdout)

            # 2. history_limit = 0 hides existing list; --resume-last falls back to last-youtube-url
            cfg_file.write_text("[playback]\nhistory_limit = 0\n", encoding="utf-8")
            res_zero_hist = subprocess.run(
                [str(OMATUBE_BIN), "--history", "--print"],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertIn("IGNORED: Playback history is disabled", res_zero_hist.stdout)
            self.assertNotIn("First Video", res_zero_hist.stdout)

            res_zero_rm = subprocess.run(
                [str(OMATUBE_BIN), "--history-remove", "--dry-run"],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertIn("IGNORED: Playback history is disabled", res_zero_rm.stdout)

            res_zero_resume = subprocess.run(
                [str(OMATUBE_BIN), "--resume-last", "--dry-run"],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertIn(yt2, res_zero_resume.stdout)
            self.assertNotIn(yt1, res_zero_resume.stdout)

            # 3. --history-clear --dry-run reports what would be cleared and does NOT delete anything
            res_clear_dry = subprocess.run(
                [str(OMATUBE_BIN), "--history-clear", "--dry-run"],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertIn("DRY RUN: would clear 3 items from history", res_clear_dry.stdout)
            self.assertTrue(hist_file.is_file())
            self.assertTrue(last_file.is_file())
            self.assertTrue(wl_file.is_file())
            self.assertEqual(read_notify_calls(notify_log), [])

            # 4. --history-clear works even with history_limit = 0 and keeps watch_later untouched
            res_clear = subprocess.run(
                [str(OMATUBE_BIN), "--history-clear"],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertIn("Cleared 3 items from history", res_clear.stdout)
            self.assertFalse(hist_file.exists())
            self.assertFalse(last_file.exists())
            self.assertTrue(wl_file.is_file())
            self.assertEqual(wl_file.read_text(encoding="utf-8"), "start=100.0\n")

            # 5. --history-clear when already empty exits cleanly
            res_clear_empty = subprocess.run(
                [str(OMATUBE_BIN), "--history-clear"],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertIn("No playback history to clear", res_clear_empty.stdout)

    def test_history_hostile_titles_corrupt_json_and_url_safety(self):
        yt_valid = "https://www.youtube.com/watch?v=UIcS6PxnDnQ"
        yt_valid2 = "https://www.youtube.com/watch?v=dQw4w9WgXcQ"
        remove_label = "Remove from history…"

        with tempfile.TemporaryDirectory() as tmp:
            home = pathlib.Path(tmp)
            stub_bin, _ = make_notify_stub(home)
            state_dir = home / ".local/state/mpv"
            state_dir.mkdir(parents=True, exist_ok=True)
            hist_file = state_dir / "omatube-history.json"
            select_log = home / "select-stdin.txt"

            env = os.environ.copy()
            env["HOME"] = tmp
            env["XDG_CONFIG_HOME"] = str(home / ".config")
            env["XDG_STATE_HOME"] = str(home / ".local" / "state")
            env["XDG_DATA_HOME"] = str(home / ".local" / "share")
            env["XDG_RUNTIME_DIR"] = tmp
            env["PATH"] = f"{stub_bin}:{env.get('PATH', '')}"

            # 1. URL validation & comma safety: bad/comma URLs never emit omatube-history_url=
            for bad_url in (
                "https://x.com/user,omatube-notifications=no/status/1234567890",
                "https://www.youtube.com/watch?v=UIcS6PxnDnQ,evil=1",
                "https://evil.example.com/watch?v=UIcS6PxnDnQ",
            ):
                with self.subTest(bad_url=bad_url):
                    res_bad = subprocess.run(
                        [str(OMATUBE_BIN), "--dry-run", bad_url],
                        capture_output=True, text=True, env=env, check=True,
                    )
                    self.assertNotIn("omatube-history_url=", res_bad.stdout)

            # 4. Corrupt JSON and non-list JSON degrade cleanly without crashing
            for corrupt in ("{not valid json", '{"url": "https://www.youtube.com/watch?v=UIcS6PxnDnQ"}', "12345"):
                hist_file.write_text(corrupt, encoding="utf-8")
                res_corrupt = subprocess.run(
                    [str(OMATUBE_BIN), "--history", "--print"],
                    capture_output=True, text=True, env=env, check=True,
                )
                self.assertIn("IGNORED: No playback history found", res_corrupt.stdout)

            # 5. Mixed bad/good entries + video literally titled "Remove from history…"
            now = int(time.time())
            mixed = [
                "not-a-dict",
                {"url": "file:///etc/passwd", "title": "Local File"},
                {"url": "https://evil.example/video", "title": "Evil Host"},
                {"url": f"{yt_valid} --script=/tmp/evil.lua", "title": "Whitespace Injection"},
                {"url": "https://x.com/a,b=1/status/99999", "title": "Comma Injection"},
                {
                    "url": yt_valid,
                    "title": "\x1b[31mRemove from history…\x1b[0m",
                    "pos": 0.0,
                    "duration": 600.0,
                    "finished": False,
                    "played_at": now - 60,
                    "source": "youtube",
                },
                {
                    "url": yt_valid2,
                    "title": "\x1b]0;Window\x07Normal\x00\x07\nVideo\x1b[0m",
                    "pos": 0.0,
                    "duration": 300.0,
                    "finished": False,
                    "played_at": now - 120,
                    "source": "youtube",
                },
            ]
            hist_file.write_text(json.dumps(mixed), encoding="utf-8")

            res_mixed = subprocess.run(
                [str(OMATUBE_BIN), "--history", "--print"],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertNotIn("Local File", res_mixed.stdout)
            self.assertNotIn("Evil Host", res_mixed.stdout)
            self.assertNotIn("Whitespace Injection", res_mixed.stdout)
            self.assertNotIn("Comma Injection", res_mixed.stdout)
            self.assertNotIn("\x1b", res_mixed.stdout)
            self.assertNotIn("\x00", res_mixed.stdout)
            self.assertIn("Remove from history… (UIcS6PxnDnQ)", res_mixed.stdout)
            self.assertIn("Normal Video", res_mixed.stdout)

            # Picking the video titled "Remove from history…" launches it rather than triggering removal
            menu_stub = stub_bin / "omarchy-menu-select"
            menu_stub.write_text(
                "#!/usr/bin/python3\n"
                "import os, pathlib, sys\n"
                "data = sys.stdin.read()\n"
                f"pathlib.Path({str(select_log)!r}).write_text(data, encoding='utf-8')\n"
                "lines = data.splitlines()\n"
                "idx = int(os.environ.get('PICK_INDEX', '-1'))\n"
                "if idx < 0:\n"
                "    raise SystemExit(1)\n"
                "parts = lines[idx].split('\\t')\n"
                "print(f'{parts[1]}\\t{parts[2]}')\n",
                encoding="utf-8",
            )
            menu_stub.chmod(0o755)

            env["PICK_INDEX"] = "0"  # row 0 = video titled "Remove from history…"
            res_pick_spoof = subprocess.run(
                [str(OMATUBE_BIN), "--history", "--dry-run"],
                capture_output=True, text=True, env=env, check=True,
            )
            self.assertIn(yt_valid, res_pick_spoof.stdout)
            self.assertNotIn("would remove", res_pick_spoof.stdout)
            piped_lines = select_log.read_text(encoding="utf-8").splitlines()
            self.assertEqual(len(piped_lines), 3)  # 2 valid videos + 1 real action row
            self.assertEqual(piped_lines[2].split("\t")[1], remove_label)
            self.assertNotEqual(piped_lines[0].split("\t")[1], remove_label)

            # 6. Lua sanitize_title strips ANSI/control chars when mpv writes history
            if shutil.which("mpv") and shutil.which("ffmpeg"):
                vid = home / "hostile.mkv"
                subprocess.run(
                    [
                        "ffmpeg", "-y", "-f", "lavfi", "-i", "color=c=black:s=16x16:r=1:d=20",
                        "-c:v", "libx264", "-preset", "ultrafast", "-g", "10", str(vid),
                    ],
                    stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, check=True,
                )
                quit_lua = home / "quit_soon.lua"
                quit_lua.write_text(
                    'mp.register_event("playback-restart", function() mp.add_timeout(0.05, function() mp.command("quit") end) end)\n',
                    encoding="utf-8",
                )
                hist_file.unlink()
                subprocess.run(
                    [
                        "mpv", "--no-config", "--vo=null", "--ao=null", "--no-terminal",
                        f"--script={LUA_SCRIPT}", f"--script={quit_lua}",
                        "--script-opts-append=omatube-active=yes",
                        "--script-opts-append=omatube-notifications=no",
                        "--script-opts-append=omatube-history_limit=5",
                        f"--script-opts-append=omatube-history_url={yt_valid}",
                        "--force-media-title=\x1b[31mHostile\x1b[0m\t\x07\x1fTitle\x1b]0;x\x07",
                        str(vid),
                    ],
                    env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, check=False,
                )
                recorded = json.loads(hist_file.read_text(encoding="utf-8"))
                self.assertEqual(recorded[0]["title"], "Hostile Title")

    def test_install_sh_pacman_conf_migration(self):
        subprocess.run(["bash", "-n", str(INSTALL_SCRIPT)], check=True)
        old_url = "https://github.com/allandehn/omatube/releases/download/repo"
        new_url = "https://github.com/allandehn/omatube/releases/download/repo-aarch64"

        def run_migrate(conf_path: pathlib.Path) -> subprocess.CompletedProcess:
            cmd = (
                "set -euo pipefail\n"
                f"source {shlex.quote(str(INSTALL_SCRIPT))}\n"
                f"migrate_pacman_conf_aarch64 {shlex.quote(str(conf_path))} {shlex.quote(old_url)} {shlex.quote(new_url)}\n"
            )
            return subprocess.run(["bash", "-c", cmd], capture_output=True, text=True, check=True)

        with tempfile.TemporaryDirectory() as tmp:
            tmp_path = pathlib.Path(tmp)

            # 1. Scoped migration: only replaces exact Server line inside [omatube], ignores [other] & commented [omatube], writes backup
            conf = tmp_path / "pacman.conf"
            orig = (
                "[options]\n"
                "Architecture = auto\n\n"
                "[other]\n"
                f"Server = {old_url}\n\n"
                "# [omatube]\n"
                f"# Server = {old_url}\n\n"
                "[omatube]\n"
                "SigLevel = Optional TrustAll\n"
                f"Server = {old_url}\n"
                f"Server = {old_url}-extra\n\n"
                "[after]\n"
                f"Server = {old_url}\n"
            )
            conf.write_text(orig, encoding="utf-8")
            conf.chmod(0o640)

            res = run_migrate(conf)
            self.assertIn("Migrating [omatube] repository URL", res.stdout)
            bak = pathlib.Path(f"{conf}.omatube-bak")
            self.assertTrue(bak.is_file())
            self.assertEqual(bak.read_text(encoding="utf-8"), orig)
            self.assertEqual(conf.stat().st_mode & 0o777, 0o640)

            expected = (
                "[options]\n"
                "Architecture = auto\n\n"
                "[other]\n"
                f"Server = {old_url}\n\n"
                "# [omatube]\n"
                f"# Server = {old_url}\n\n"
                "[omatube]\n"
                "SigLevel = Optional TrustAll\n"
                f"Server = {new_url}\n"
                f"Server = {old_url}-extra\n\n"
                "[after]\n"
                f"Server = {old_url}\n"
            )
            self.assertEqual(conf.read_text(encoding="utf-8"), expected)

            # 2. Re-running on already-migrated file is a strict no-op (does not touch file or backup)
            bak.write_text("KEEP_BAK\n", encoding="utf-8")
            res2 = run_migrate(conf)
            self.assertEqual(res2.stdout, "")
            self.assertEqual(conf.read_text(encoding="utf-8"), expected)
            self.assertEqual(bak.read_text(encoding="utf-8"), "KEEP_BAK\n")

            # 3. Commented-out [omatube] with legacy Server line is ignored (no change, no backup)
            commented = tmp_path / "commented.conf"
            commented_orig = f"# [omatube]\nServer = {old_url}\n"
            commented.write_text(commented_orig, encoding="utf-8")
            res3 = run_migrate(commented)
            self.assertEqual(res3.stdout, "")
            self.assertEqual(commented.read_text(encoding="utf-8"), commented_orig)
            self.assertFalse(pathlib.Path(f"{commented}.omatube-bak").exists())

            # 4. Also verify piped stdin execution (`bash -s` like `curl ... | bash`) evaluates past the source guard cleanly
            # by checking the guard evaluates false when BASH_SOURCE[0] is empty or matches $0
            piped_check = subprocess.run(
                ["bash", "-s"],
                input=(
                    "set -euo pipefail\n"
                    'if [[ -n ${BASH_SOURCE[0]:-} && ${BASH_SOURCE[0]} != "$0" ]]; then echo SOURCED; else echo MAIN; fi\n'
                ),
                capture_output=True, text=True, check=True,
            )
            self.assertEqual(piped_check.stdout.strip(), "MAIN")

    def test_console_engine_queue_playlists_and_history_age(self):
        with tempfile.TemporaryDirectory() as tmp:
            tmp_path = pathlib.Path(tmp)
            stub_bin = tmp_path / "stub-bin"
            stub_bin.mkdir(parents=True, exist_ok=True)

            # Stub yt-dlp for flat playlist JSON expansion and watch?v=...&list=...
            ytdlp_stub = stub_bin / "yt-dlp"
            ytdlp_stub.write_text(
                "#!/usr/bin/python3\n"
                "import json, sys\n"
                "print(json.dumps({\n"
                "  'title': 'Console Playlist',\n"
                "  'entries': [\n"
                "    {'id': 'vid11111111', 'title': 'First Track', 'duration': 60.0},\n"
                "    {'id': 'vid22222222', 'title': 'Second Track', 'duration': 90.0},\n"
                "    {'id': 'vid33333333', 'title': 'Third Track', 'duration': 120.0},\n"
                "  ]\n"
                "}))\n",
                encoding="utf-8",
            )
            ytdlp_stub.chmod(0o755)

            cfg_dir = tmp_path / ".config" / "omatube"
            cfg_dir.mkdir(parents=True, exist_ok=True)
            (cfg_dir / "config.toml").write_text(
                "[playback]\nuse_cookies = false\nnotifications = false\n",
                encoding="utf-8",
            )

            env = os.environ.copy()
            env["HOME"] = tmp
            env["XDG_CONFIG_HOME"] = str(tmp_path / ".config")
            env["XDG_STATE_HOME"] = str(tmp_path / ".local" / "state")
            env["XDG_DATA_HOME"] = str(tmp_path / ".local" / "share")
            env["XDG_RUNTIME_DIR"] = tmp
            env["PATH"] = f"{stub_bin}:{env.get('PATH', '')}"

            # 1. Queue videos and playlists via CLI
            subprocess.run(
                [str(OMATUBE_BIN), "--queue", "https://youtu.be/aaaaaaaaaaa?t=10"],
                env=env, check=True, stdout=subprocess.DEVNULL,
            )
            subprocess.run(
                [str(OMATUBE_BIN), "--queue", "https://music.youtube.com/playlist?list=OLAK5uy_testlist"],
                env=env, check=True, stdout=subprocess.DEVNULL,
            )
            subprocess.run(
                [str(OMATUBE_BIN), "--play-next", "https://youtu.be/bbbbbbbbbbb"],
                env=env, check=True, stdout=subprocess.DEVNULL,
            )

            q_list = json.loads(subprocess.check_output(
                [str(OMATUBE_BIN), "queue", "list", "--json"], env=env, text=True
            ))
            nodes = q_list["nodes"]
            self.assertEqual(len(nodes), 3)
            self.assertEqual(nodes[0]["url"], "https://www.youtube.com/watch?v=aaaaaaaaaaa")
            self.assertEqual(nodes[1]["url"], "https://www.youtube.com/watch?v=bbbbbbbbbbb")
            self.assertEqual(nodes[2]["kind"], "playlist")
            self.assertEqual(nodes[2]["title"], "Console Playlist")
            self.assertEqual(len(nodes[2]["items"]), 3)

            # queue status --json works even without mpv running
            status = json.loads(subprocess.check_output(
                [str(OMATUBE_BIN), "queue", "status", "--json"], env=env, text=True
            ))
            self.assertEqual(status["queue_count"], 3)
            self.assertFalse(status["player"]["running"])

            # Stub mpv so queue next / prev / remove can be exercised without spawning GUI
            mpv_log = tmp_path / "mpv-stub-calls.jsonl"
            mpv_stub = stub_bin / "mpv"
            mpv_stub.write_text(
                "#!/usr/bin/python3\n"
                "import json, pathlib, sys\n"
                f"with pathlib.Path({str(mpv_log)!r}).open('a', encoding='utf-8') as f:\n"
                "    f.write(json.dumps(sys.argv[1:]) + '\\n')\n",
                encoding="utf-8",
            )
            mpv_stub.chmod(0o755)
            uwsm_stub = stub_bin / "uwsm-app"
            uwsm_stub.write_text("#!/bin/sh\nshift\nexec \"$@\"\n", encoding="utf-8")
            uwsm_stub.chmod(0o755)

            subprocess.run([str(OMATUBE_BIN), "queue", "next"], env=env, check=True)
            subprocess.run([str(OMATUBE_BIN), "queue", "prev"], env=env, check=True)
            mpv_calls = [json.loads(l) for l in mpv_log.read_text(encoding="utf-8").splitlines() if l.strip()]
            self.assertEqual(len(mpv_calls), 2)
            self.assertEqual(mpv_calls[0][-1], "https://www.youtube.com/watch?v=bbbbbbbbbbb")
            self.assertEqual(mpv_calls[1][-1], "https://www.youtube.com/watch?v=aaaaaaaaaaa")

            # Remove second item, dry-run clear keeps items, then real clear empties queue
            subprocess.run([str(OMATUBE_BIN), "queue", "remove", nodes[1]["id"]], env=env, check=True)
            q_after_rm = json.loads(subprocess.check_output(
                [str(OMATUBE_BIN), "queue", "list", "--json"], env=env, text=True
            ))
            self.assertEqual(len(q_after_rm["nodes"]), 2)
            dry_clear = subprocess.check_output(
                [str(OMATUBE_BIN), "queue", "clear", "--dry-run"], env=env, text=True
            )
            self.assertIn("DRY RUN: would clear 2 queue items", dry_clear)
            q_after_dry_clear = json.loads(subprocess.check_output(
                [str(OMATUBE_BIN), "queue", "list", "--json"], env=env, text=True
            ))
            self.assertEqual(len(q_after_dry_clear["nodes"]), 2)
            subprocess.run([str(OMATUBE_BIN), "queue", "clear"], env=env, check=True, stdout=subprocess.DEVNULL)
            q_cleared = json.loads(subprocess.check_output(
                [str(OMATUBE_BIN), "queue", "list", "--json"], env=env, text=True
            ))
            self.assertEqual(len(q_cleared["nodes"]), 0)

            # 2. Mixed watch?v=...&list=... expansion via --single (dry-run) and --internal-expand-playlist
            dry_single = subprocess.check_output(
                [str(OMATUBE_BIN), "--dry-run", "--single", "https://www.youtube.com/watch?v=vid22222222&list=PLxyz"],
                env=env, text=True,
            )
            self.assertIn("https://www.youtube.com/watch?v=vid22222222", dry_single)
            self.assertIn("--idle=yes", dry_single)

            dry_pl = subprocess.check_output(
                [str(OMATUBE_BIN), "--dry-run", "--playlist", "https://www.youtube.com/watch?v=vid22222222&list=PLxyz"],
                env=env, text=True,
            )
            self.assertIn("playlist", dry_pl)

            # Background expander merges tracks and points CurrentIndex at vid22222222 (index 1)
            q_file = tmp_path / ".local" / "state" / "mpv" / "omatube-queue.json"
            q_file.parent.mkdir(parents=True, exist_ok=True)
            q_file.write_text(json.dumps({
                "version": 1,
                "active_node_id": "pl_expand",
                "active_track_id": "t_seed",
                "nodes": [{
                    "id": "pl_expand",
                    "kind": "playlist",
                    "url": "https://www.youtube.com/playlist?list=PLxyz",
                    "title": "Loading playlist…",
                    "source": "youtube",
                    "expanding": True,
                    "current_index": 0,
                    "items": [{
                        "id": "t_seed",
                        "url": "https://www.youtube.com/watch?v=vid22222222",
                        "title": "https://www.youtube.com/watch?v=vid22222222",
                        "pos": 15,
                    }],
                }],
            }), encoding="utf-8")
            subprocess.run(
                [
                    str(OMATUBE_BIN), "--internal-expand-playlist",
                    "--node-id=pl_expand",
                    "--playlist-url=https://www.youtube.com/playlist?list=PLxyz",
                    "--initial-video=vid22222222",
                ],
                env=env, check=True,
            )
            q_exp = json.loads(q_file.read_text(encoding="utf-8"))
            self.assertFalse(q_exp["nodes"][0].get("expanding", False))
            self.assertEqual(q_exp["nodes"][0]["current_index"], 1)
            self.assertEqual(len(q_exp["nodes"][0]["items"]), 3)
            self.assertEqual(q_exp["nodes"][0]["items"][1]["id"], "t_seed")

            # 3. Age-based --history-clear 1w and history list --json
            hist_file = tmp_path / ".local" / "state" / "mpv" / "omatube-history.json"
            wl_dir = tmp_path / ".local" / "state" / "mpv" / "watch_later"
            wl_dir.mkdir(parents=True, exist_ok=True)
            wl_marker = wl_dir / hashlib.md5(b"https://www.youtube.com/watch?v=old11111111").hexdigest().upper()
            wl_marker.write_text("start=42\n", encoding="utf-8")

            now_ts = time.time()
            hist_file.write_text(json.dumps([
                {"url": "https://www.youtube.com/watch?v=new11111111", "title": "Fresh Video", "pos": 10, "played_at": now_ts - 3600, "source": "youtube"},
                {"url": "https://www.youtube.com/watch?v=old11111111", "title": "Old Video", "pos": 42, "played_at": now_ts - 14 * 86400, "source": "youtube"},
            ]), encoding="utf-8")

            dry_age = subprocess.check_output(
                [str(OMATUBE_BIN), "--history-clear", "1w", "--dry-run"], env=env, text=True
            )
            self.assertIn("would remove 1 entry older than 1w", dry_age)
            self.assertEqual(len(json.loads(hist_file.read_text(encoding="utf-8"))), 2)

            subprocess.run([str(OMATUBE_BIN), "--history-clear", "1w"], env=env, check=True, stdout=subprocess.DEVNULL)
            hist_listed = json.loads(subprocess.check_output(
                [str(OMATUBE_BIN), "history", "list", "--json"], env=env, text=True
            ))
            self.assertEqual(len(hist_listed), 1)
            self.assertEqual(hist_listed[0]["title"], "Fresh Video")
            self.assertTrue(wl_marker.exists())

            # 4. Real headless mpv EOF -> Inbox-Zero prune -> IPC loadfile -> final EOF exits cleanly
            if not shutil.which("mpv"):
                return

            with tempfile.TemporaryDirectory() as mpv_tmp:
                mpv_root = pathlib.Path(mpv_tmp)
                (mpv_root / ".config" / "omatube").mkdir(parents=True, exist_ok=True)
                (mpv_root / ".config" / "omatube" / "config.toml").write_text(
                    "[playback]\nuse_cookies = false\nnotifications = false\nautoplay = true\nsingle_instance = true\n",
                    encoding="utf-8",
                )
                mpv_state = mpv_root / ".local" / "state" / "mpv"
                mpv_state.mkdir(parents=True, exist_ok=True)
                sock_dir = mpv_root / "mpv-youtube"
                sock_dir.mkdir(parents=True, exist_ok=True)
                sock_path = sock_dir / "engine.sock"

                item1_url = "av://lavfi:color=c=black:s=16x16:d=0.6"
                item2_url = "av://lavfi:color=c=blue:s=16x16:d=0.6"
                mpv_q_file = mpv_state / "omatube-queue.json"
                mpv_q_file.write_text(json.dumps({
                    "version": 1,
                    "active_node_id": "v_one",
                    "nodes": [
                        {"id": "v_one", "kind": "video", "url": item1_url, "title": "Clip 1", "source": "other"},
                        {"id": "v_two", "kind": "video", "url": item2_url, "title": "Clip 2", "source": "other"},
                    ],
                }), encoding="utf-8")

                mpv_env = os.environ.copy()
                mpv_env["HOME"] = mpv_tmp
                mpv_env["XDG_CONFIG_HOME"] = str(mpv_root / ".config")
                mpv_env["XDG_STATE_HOME"] = str(mpv_root / ".local" / "state")
                mpv_env["XDG_DATA_HOME"] = str(mpv_root / ".local" / "share")
                mpv_env["XDG_RUNTIME_DIR"] = mpv_tmp

                proc = subprocess.Popen(
                    [
                        "mpv",
                        "--no-config",
                        "--vo=null",
                        "--ao=null",
                        "--no-terminal",
                        "--idle=yes",
                        f"--script={LUA_SCRIPT}",
                        f"--input-ipc-server={sock_path}",
                        "--script-opts-append=omatube-active=yes",
                        "--script-opts-append=omatube-notifications=no",
                        "--script-opts-append=omatube-queue_active=yes",
                        f"--script-opts-append=omatube-omatube_bin={OMATUBE_BIN}",
                        f"--script-opts-append=omatube-ipc_socket={sock_path}",
                        "--script-opts-append=omatube-node_id=v_one",
                        item1_url,
                    ],
                    env=mpv_env,
                    stdout=subprocess.DEVNULL,
                    stderr=subprocess.PIPE,
                    text=True,
                )
                try:
                    rc = proc.wait(timeout=15)
                except subprocess.TimeoutExpired:
                    proc.kill()
                    _, stderr_out = proc.communicate()
                    self.fail(f"mpv did not exit cleanly after final queue EOF; queue={mpv_q_file.read_text()} stderr={stderr_out}")

                _, stderr_out = proc.communicate()
                self.assertEqual(rc, 0, msg=f"stderr={stderr_out}")
                self.assertNotIn("youtube-progress-sync", stderr_out)
                final_q = json.loads(mpv_q_file.read_text(encoding="utf-8"))
                self.assertEqual(len(final_q["nodes"]), 0)
                self.assertEqual(final_q.get("active_node_id", ""), "")

    def test_release_archive_contains_no_sigpipe(self):
        subprocess.run(["bash", "-n", str(RELEASE_SCRIPT)], check=True)
        with tempfile.TemporaryDirectory() as tmp:
            tmp_path = pathlib.Path(tmp)
            db_src = tmp_path / "db-src"
            pkg_src = tmp_path / "pkg-src"
            (db_src / "omatube-0.3.1-1").mkdir(parents=True)
            (db_src / "omatube-0.3.1-1" / "desc").write_text("omatube\n", encoding="utf-8")
            (pkg_src / "usr" / "bin").mkdir(parents=True)
            (pkg_src / "usr" / "bin" / "omatube").write_bytes(b"ELF")

            # Add thousands of extra entries after the matching file so piping tar | grep -q
            # would trigger SIGPIPE on early grep exit if unbuffered/piped directly.
            (db_src / "z-pad").mkdir()
            (pkg_src / "z-pad").mkdir()
            for i in range(2500):
                (db_src / "z-pad" / f"filler-entry-with-long-name-{i:04d}").write_bytes(b"x")
                (pkg_src / "z-pad" / f"filler-entry-with-long-name-{i:04d}").write_bytes(b"x")

            db_archive = tmp_path / "omatube.db"
            pkg_archive = tmp_path / "omatube-0.3.1-1-x86_64.pkg.tar.zst"
            subprocess.run(["tar", "-czf", str(db_archive), "-C", str(db_src), "."], check=True)
            subprocess.run(["tar", "--zstd", "-cf", str(pkg_archive), "-C", str(pkg_src), "usr", "z-pad"], check=True)

            script = (
                "set -euo pipefail\n"
                f"source {shlex.quote(str(RELEASE_SCRIPT))}\n"
                f"archive_contains gzip {shlex.quote(str(db_archive))} -E '(^|\\./)omatube-0\\.3\\.1-1/'\n"
                f"archive_contains zstd {shlex.quote(str(pkg_archive))} -x 'usr/bin/omatube'\n"
                f"if archive_contains zstd {shlex.quote(str(pkg_archive))} -x 'usr/bin/missing'; then exit 99; fi\n"
                "echo ARCHIVE_CONTAINS_OK\n"
            )
            res = subprocess.run(["bash", "-c", script], capture_output=True, text=True, check=True)
            self.assertEqual(res.stdout.strip(), "ARCHIVE_CONTAINS_OK")

    def test_quickshell_plugin_manifest_and_console_model_js(self):
        manifest_path = PLUGIN_DIR / "manifest.json"
        self.assertTrue(manifest_path.is_file())
        manifest = json.loads(manifest_path.read_text(encoding="utf-8"))
        self.assertEqual(manifest["id"], "allandehn.omatube")
        self.assertEqual(manifest["kinds"], ["overlay"])
        self.assertEqual(manifest["entryPoints"]["overlay"], "Console.qml")

        if shutil.which("omarchy"):
            res = subprocess.run(
                ["omarchy", "plugin", "validate", str(PLUGIN_DIR)],
                capture_output=True, text=True, check=True,
            )
            self.assertEqual(res.returncode, 0, msg=res.stderr)

        # Ensure every QML Text item explicitly enforces PlainText format (no untrusted AutoText HTML).
        qml_text = (PLUGIN_DIR / "Console.qml").read_text(encoding="utf-8")
        en_json = json.loads((PLUGIN_DIR / "i18n" / "en.json").read_text(encoding="utf-8"))
        text_blocks = qml_text.split("Text {")[1:]
        self.assertGreaterEqual(len(text_blocks), 8)
        for blk in text_blocks:
            head = "\n".join(blk.splitlines()[:5])
            self.assertIn("textFormat: Text.PlainText", head, msg=f"Text block missing PlainText:\n{head}")

        # Regression checks for console UI review fixes and v0.3.4 polish
        self.assertIn("console.emptyCommand", en_json)
        self.assertIn("console.hiddenAudioOnly", en_json)
        self.assertIn('strings.t("console.emptyCommand")', qml_text)
        self.assertIn("activeFocusOnPress: root.inInputMode", qml_text)
        self.assertIn("z: root.inInputMode ? 2 : -1", qml_text)
        self.assertIn("event.isAutoRepeat", qml_text)
        self.assertIn("confirmOpenedAt", qml_text)
        footer_start = qml_text.index("readonly property var footerLines: {")
        footer_block = qml_text[footer_start:qml_text.index("\n  }", footer_start) + 4]
        self.assertIn('"space"', footer_block)
        self.assertIn('"enter"', footer_block)
        self.assertIn('"?"', footer_block)
        self.assertNotIn("run command", footer_block)
        self.assertIn("font.pixelSize: Style.font.body", qml_text)
        self.assertIn('["omatube", "config", "set", "autoplay", "toggle"]', qml_text)
        self.assertIn('["omatube", "config", "set", "audio", "toggle"]', qml_text)
        self.assertIn('["omatube", "player", "hide"]', qml_text)
        self.assertIn('["omatube", "player", "show"]', qml_text)
        self.assertIn("showProgressBar", qml_text)
        self.assertIn("effectiveProgress", qml_text)

        if not shutil.which("node"):
            self.skipTest("node not installed")

        js_test = r'''
const assert = require("assert");
const fs = require("fs");
const vm = require("vm");
const code = fs.readFileSync(process.argv[1], "utf8");
const ctx = vm.createContext({ Date, Math, Number, String, Array, Object, RegExp });
vm.runInContext(code, ctx);

// 1. Markup-shaped untrusted titles are preserved verbatim as plain text without losing content
const qState = {
  version: 1,
  active_node_id: "pl_1",
  active_track_id: "t_2",
  nodes: [
    {
      id: "pl_1",
      kind: "playlist",
      url: "https://music.youtube.com/playlist?list=PL123",
      title: "Focus\t<img src=\"https://example.invalid/x\"> Mix",
      source: "youtube_music",
      current_index: 1,
      items: [
        { id: "t_1", url: "https://www.youtube.com/watch?v=11111111111", title: "Track One", pos: 15, duration: 120, source: "youtube_music" },
        { id: "t_2", url: "https://www.youtube.com/watch?v=22222222222", title: "Track Two", pos: 45, duration: 180, source: "youtube_music" },
      ]
    },
    {
      id: "v_2",
      kind: "video",
      url: "https://x.com/user/status/999",
      title: "X Clip",
      source: "x",
      pos: 0,
      duration: 90
    },
    {
      id: "v_3",
      kind: "video",
      url: "https://www.youtube.com/watch?v=44444444444",
      title: "Partial Clip",
      source: "youtube",
      pos: 45,
      duration: 180
    }
  ]
};

const rows = ctx.buildQueueRows(qState, "", null);
assert.strictEqual(rows.length, 3);
assert.strictEqual(rows[0].rowKind, "playlist");
assert.strictEqual(rows[0].progress, 0);
assert.strictEqual(rows[0].glyph, "▶");
assert.strictEqual(rows[0].label, "Focus <img src=\"https://example.invalid/x\"> Mix");
assert(rows[0].subtext.includes("Playing · Playlist · YT Music · 2 tracks"));
assert(rows[0].subtext.includes("2/2"));
assert.strictEqual(rows[1].glyph, "𝕏");
assert.strictEqual(rows[1].progress, 0);
assert(rows[1].subtext.startsWith("X · "));
assert(Math.abs(rows[2].progress - 0.25) < 1e-6);
assert.strictEqual(ctx.findPlayingRowIndex(rows), 0);

// Player meta line with hidden state
assert(ctx.formatPlayerMeta("youtube", 60, 120, true).includes("Hidden"));
assert(!ctx.formatPlayerMeta("youtube", 60, 120, false).includes("Hidden"));

// Non-first active item is found by findPlayingRowIndex
const qSecond = Object.assign({}, qState, { active_node_id: "v_2", active_track_id: "" });
assert.strictEqual(ctx.findPlayingRowIndex(ctx.buildQueueRows(qSecond, "", null)), 1);

// Status pills (lowercase)
assert.strictEqual(ctx.resolveAutoplayPill({ autoplay: true }), "autoplay");
assert.strictEqual(ctx.resolveAutoplayPill({ autoplay: false }), "single");
assert.strictEqual(ctx.resolveAudioPill({ running: true, "audio-channels": "mono" }, { audio: "stereo" }), "mono");
assert.strictEqual(ctx.resolveAudioPill({ running: true, "audio-channels": "auto-safe" }, { audio: "mono" }), "stereo");
assert.strictEqual(ctx.resolveAudioPill({ running: false }, { audio: "mono" }), "mono");
assert.strictEqual(ctx.resolveAudioPill({ running: false }, { audio: "default" }), "stereo");

// Filter fuzzy match
assert.strictEqual(ctx.buildQueueRows(qState, "x clip", null).length, 1);

// Folder drilldown
const folderRows = ctx.buildFolderRows(ctx.findNode(qState, "pl_1"), "pl_1", "t_2", "", null);
assert.strictEqual(folderRows.length, 2);
assert.strictEqual(folderRows[1].active, true);
assert.strictEqual(folderRows[1].glyph, "▶");
assert(Math.abs(folderRows[1].progress - 0.25) < 1e-6);
assert(folderRows[1].subtext.startsWith("Playing · 2/2 · YT Music"));

// History date grouping, clock time, "in" wording, and excluding playing URL
const nowDate = new Date(2026, 11, 18, 20, 0, 0);
const nowSec = nowDate.getTime() / 1000;
const yestSec = new Date(2026, 11, 17, 21, 52, 0).getTime() / 1000;
const wedSec = new Date(2026, 11, 16, 14, 15, 0).getTime() / 1000;
const histRows = ctx.buildHistoryRows([
  { url: "https://www.youtube.com/watch?v=playingnow1", title: "Currently Playing", pos: 10, duration: 100, finished: false, played_at: nowSec - 60, source: "youtube" },
  { url: "https://www.youtube.com/watch?v=11111111111", title: "Today Clip", pos: 2100, duration: 8160, finished: false, played_at: nowSec - 600, source: "youtube" },
  { url: "https://www.youtube.com/watch?v=22222222222", title: "Yesterday Clip", pos: 6300, duration: 6300, finished: true, played_at: yestSec, source: "youtube" },
  { url: "https://music.youtube.com/watch?v=33333333333", title: "Older Mix", pos: 34, duration: 0, finished: false, played_at: wedSec, source: "youtube_music" }
], "", nowSec, null, "https://www.youtube.com/watch?v=playingnow1");
assert.strictEqual(histRows.length, 6);
assert.strictEqual(histRows[0].rowKind, "section");
assert.strictEqual(histRows[0].label, "TODAY");
assert.strictEqual(histRows[1].rowKind, "history");
assert(histRows[1].subtext.includes("YouTube · 35m in"));
assert(histRows[1].progress > 0 && histRows[1].progress < 1);
assert(/^\d{2}:\d{2}$/.test(histRows[1].clockTime));
assert.strictEqual(histRows[2].rowKind, "section");
assert.strictEqual(histRows[2].label, "YESTERDAY");
assert(histRows[3].subtext.includes("Watched · 1h 45m"));
assert.strictEqual(histRows[3].progress, 1.0);
assert.strictEqual(histRows[4].rowKind, "section");
assert.strictEqual(histRows[4].label, "Wed 2026-12-16");
assert(histRows[5].subtext.includes("YT Music · 34s in"));
assert.strictEqual(ctx.nextSelectableIndex(histRows, 1, 1), 3);
assert.strictEqual(ctx.nextSelectableIndex(histRows, 3, -1), 1);

// Slash command filtering (no icon!), ghost completion & parsing
const cmdMatches = ctx.filterCommands("/his");
assert(cmdMatches.some(c => c.label === "/history"));
assert(cmdMatches.some(c => c.label === "/history clear"));
assert(cmdMatches.every(c => c.glyph === ""));
assert(ctx.filterCommands("/hide").some(c => c.label === "/hide"));
assert(ctx.filterCommands("/show").some(c => c.label === "/show"));
assert(ctx.filterCommands("/audio").some(c => c.label === "/hide"));
assert(ctx.filterCommands("/video").some(c => c.label === "/show"));
assert.strictEqual(ctx.filterCommands("/zzz").length, 0);
assert.strictEqual(ctx.commandGhostSuffix("/his", "/history"), "tory");
assert.strictEqual(ctx.commandGhostSuffix("/help", "/help"), "");
const parsedClear = ctx.parseSlashCommand("/history clear 1w");
assert.strictEqual(parsedClear.cmd, "/history clear");
assert.strictEqual(parsedClear.arg, "1w");
assert.strictEqual(ctx.HELP_SECTIONS.map(s => s.title).join(","), "PLAYBACK,NAVIGATION,COMMANDS");
assert.strictEqual(ctx.buildPlaylistPromptRows(null).length, 2);
assert.strictEqual(ctx.isSafePromptPath("/tmp/omatube-prompt-12345/selection", "selection"), true);
assert.strictEqual(ctx.isSafePromptPath("/home/user/.bashrc", "selection"), false);
assert.strictEqual(ctx.isSafePromptPath("/tmp/omatube-prompt-123/../../etc/passwd", "selection"), false);
console.log("CONSOLE_MODEL_OK");
'''
        res_js = subprocess.run(["node", "-e", js_test, str(PLUGIN_DIR / "ConsoleModel.js")], capture_output=True, text=True, check=True)
        self.assertEqual(res_js.stdout.strip(), "CONSOLE_MODEL_OK")

    def test_console_cli_state_player_config_and_summon_roundtrip(self):
        with tempfile.TemporaryDirectory() as tmp:
            tmp_path = pathlib.Path(tmp)
            stub_bin = tmp_path / "stub-bin"
            stub_bin.mkdir(parents=True, exist_ok=True)
            summon_log = tmp_path / "summon-calls.jsonl"

            # Fake installed plugin manifest so SummonConsole/PickPlaylistChoice activates
            installed_plugin = tmp_path / ".config" / "omarchy" / "plugins" / "allandehn.omatube"
            installed_plugin.mkdir(parents=True, exist_ok=True)
            (installed_plugin / "manifest.json").write_text('{"schemaVersion":1,"id":"allandehn.omatube"}', encoding="utf-8")

            # Fake omarchy-shell handling both console summon and playlist-prompt selectionFile/doneFile
            shell_stub = stub_bin / "omarchy-shell"
            shell_stub.write_text(
                "#!/usr/bin/python3\n"
                "import json, pathlib, sys\n"
                f"log_p = pathlib.Path({str(summon_log)!r})\n"
                "with log_p.open('a', encoding='utf-8') as f:\n"
                "    f.write(json.dumps(sys.argv[1:]) + '\\n')\n"
                "if len(sys.argv) >= 5 and sys.argv[1] == 'shell' and sys.argv[2] == 'summon':\n"
                "    payload = json.loads(sys.argv[4])\n"
                "    if payload.get('mode') == 'playlist-prompt':\n"
                "        pathlib.Path(payload['selectionFile']).write_text('playlist\\n', encoding='utf-8')\n"
                "        pathlib.Path(payload['doneFile']).write_text('', encoding='utf-8')\n"
                "    print('ok')\n",
                encoding="utf-8",
            )
            shell_stub.chmod(0o755)

            env = os.environ.copy()
            env["HOME"] = tmp
            env["XDG_CONFIG_HOME"] = str(tmp_path / ".config")
            env["XDG_STATE_HOME"] = str(tmp_path / ".local" / "state")
            env["XDG_DATA_HOME"] = str(tmp_path / ".local" / "share")
            env["XDG_RUNTIME_DIR"] = tmp
            env["PATH"] = f"{stub_bin}:{env.get('PATH', '')}"

            # 1. config set autoplay off -> on -> toggle, audio mono/stereo/toggle, hide_player
            out_off = subprocess.check_output([str(OMATUBE_BIN), "config", "set", "autoplay", "off"], env=env, text=True)
            self.assertIn("autoplay = false", out_off)
            out_tog = subprocess.check_output([str(OMATUBE_BIN), "config", "set", "autoplay", "toggle"], env=env, text=True)
            self.assertIn("autoplay = true", out_tog)
            out_audio_tog1 = subprocess.check_output([str(OMATUBE_BIN), "config", "set", "audio", "toggle"], env=env, text=True)
            self.assertIn("audio = mono", out_audio_tog1)
            out_audio_tog2 = subprocess.check_output([str(OMATUBE_BIN), "config", "set", "audio", "toggle"], env=env, text=True)
            self.assertIn("audio = stereo", out_audio_tog2)
            subprocess.run([str(OMATUBE_BIN), "player", "hide"], env=env, check=True, stdout=subprocess.DEVNULL)
            st_hidden = json.loads(subprocess.check_output([str(OMATUBE_BIN), "console-state", "--json"], env=env, text=True))
            self.assertTrue(st_hidden["config"]["hide_player"])
            dry_hidden = subprocess.check_output(
                [str(OMATUBE_BIN), "--dry-run", "https://www.youtube.com/watch?v=UIcS6PxnDnQ"],
                env=env, text=True,
            )
            self.assertIn("--force-window=no", dry_hidden)
            self.assertIn("--vid=no", dry_hidden)
            subprocess.run([str(OMATUBE_BIN), "player", "show"], env=env, check=True, stdout=subprocess.DEVNULL)
            st_shown = json.loads(subprocess.check_output([str(OMATUBE_BIN), "console-state", "--json"], env=env, text=True))
            self.assertFalse(st_shown["config"]["hide_player"])

            # 2. console-state --json aggregates queue, history, player, config
            state_dir = tmp_path / ".local" / "state" / "mpv"
            state_dir.mkdir(parents=True, exist_ok=True)
            (state_dir / "omatube-queue.json").write_text(json.dumps({
                "version": 1,
                "active_node_id": "v1",
                "nodes": [{"id": "v1", "kind": "video", "url": "https://www.youtube.com/watch?v=UIcS6PxnDnQ", "title": "Queued 1", "source": "youtube"}],
            }), encoding="utf-8")
            (state_dir / "omatube-history.json").write_text(json.dumps([
                {"url": "https://www.youtube.com/watch?v=dQw4w9WgXcQ", "title": "History 1", "pos": 10, "played_at": 1700000000, "source": "youtube"},
            ]), encoding="utf-8")

            cstate = json.loads(subprocess.check_output([str(OMATUBE_BIN), "console-state", "--json"], env=env, text=True))
            self.assertEqual(len(cstate["queue"]["nodes"]), 1)
            self.assertEqual(len(cstate["history"]), 1)
            self.assertTrue(cstate["config"]["autoplay"])
            self.assertFalse(cstate["player"]["running"])

            # 3. history remove drops entry from JSON without touching watch_later
            wl_dir = state_dir / "watch_later"
            wl_dir.mkdir(parents=True, exist_ok=True)
            wl_file = wl_dir / hashlib.md5(b"https://www.youtube.com/watch?v=dQw4w9WgXcQ").hexdigest().upper()
            wl_file.write_text("start=10\n", encoding="utf-8")
            subprocess.run([str(OMATUBE_BIN), "history", "remove", "https://www.youtube.com/watch?v=dQw4w9WgXcQ"], env=env, check=True, stdout=subprocess.DEVNULL)
            cstate2 = json.loads(subprocess.check_output([str(OMATUBE_BIN), "console-state", "--json"], env=env, text=True))
            self.assertEqual(len(cstate2["history"]), 0)
            self.assertTrue(wl_file.exists())

            # 4. console summon & --resume-last summon when queue non-empty
            subprocess.run([str(OMATUBE_BIN), "console"], env=env, check=True)
            subprocess.run([str(OMATUBE_BIN), "--resume-last"], env=env, check=True)
            calls = [json.loads(l) for l in summon_log.read_text(encoding="utf-8").splitlines() if l.strip()]
            self.assertGreaterEqual(len(calls), 2)
            self.assertEqual(calls[0][:3], ["shell", "summon", "allandehn.omatube"])
            self.assertEqual(json.loads(calls[0][3])["view"], "queue")
            self.assertEqual(json.loads(calls[1][3])["mode"], "console")

            # 5. Live headless mpv with omatube player toggle-pause & audio mono
            if shutil.which("mpv"):
                sock_dir = tmp_path / "mpv-youtube"
                sock_dir.mkdir(parents=True, exist_ok=True)
                sock_path = sock_dir / "player.sock"
                proc = subprocess.Popen(
                    [
                        "mpv", "--no-config", "--vo=null", "--ao=null", "--no-terminal", "--idle=yes",
                        "--wayland-app-id=dk.allandehn.mpv-youtube",
                        f"--input-ipc-server={sock_path}",
                        "av://lavfi:color=c=black:s=16x16:d=30",
                    ],
                    env=env,
                    stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                )
                try:
                    for _ in range(30):
                        if sock_path.exists():
                            break
                        time.sleep(0.05)
                    subprocess.run([str(OMATUBE_BIN), "player", "toggle-pause"], env=env, check=True, stdout=subprocess.DEVNULL)
                    subprocess.run([str(OMATUBE_BIN), "player", "audio", "mono"], env=env, check=True, stdout=subprocess.DEVNULL)
                    st = json.loads(subprocess.check_output([str(OMATUBE_BIN), "console-state", "--json"], env=env, text=True))
                    self.assertTrue(st["player"]["running"])
                    self.assertTrue(st["player"]["pause"])
                    self.assertEqual(st["player"]["audio-channels"], "mono")
                    # Hide & show live headless mpv (disable Hyprland focus call)
                    no_hypr_env = env.copy()
                    no_hypr_env["HYPRLAND_INSTANCE_SIGNATURE"] = ""
                    subprocess.run([str(OMATUBE_BIN), "player", "hide"], env=no_hypr_env, check=True, stdout=subprocess.DEVNULL)
                    hid_ok = False
                    for _ in range(30):
                        st_h = json.loads(subprocess.check_output([str(OMATUBE_BIN), "console-state", "--json"], env=no_hypr_env, text=True))
                        if st_h["config"]["hide_player"] and st_h["player"].get("vid") is False and st_h["player"].get("vo-configured") is False:
                            hid_ok = True
                            break
                        time.sleep(0.05)
                    self.assertTrue(hid_ok)
                    subprocess.run([str(OMATUBE_BIN), "player", "show"], env=no_hypr_env, check=True, stdout=subprocess.DEVNULL)
                    shown_ok = False
                    for _ in range(30):
                        st_s = json.loads(subprocess.check_output([str(OMATUBE_BIN), "console-state", "--json"], env=no_hypr_env, text=True))
                        if (not st_s["config"]["hide_player"]) and st_s["player"].get("vo-configured") is True and st_s["player"].get("vid") is not False:
                            shown_ok = True
                            break
                        time.sleep(0.05)
                    self.assertTrue(shown_ok)
                finally:
                    proc.terminate()
                    proc.wait(timeout=5)

            # 6. Ambiguous watch?v=...&list=... uses /tmp regardless of TMPDIR, triggers playlist-prompt summon, and queues whole playlist
            custom_tmp = tmp_path / "custom-tmp"
            custom_tmp.mkdir(parents=True, exist_ok=True)
            env["TMPDIR"] = str(custom_tmp)

            ytdlp_stub = stub_bin / "yt-dlp"
            ytdlp_stub.write_text(
                "#!/usr/bin/python3\n"
                "import json\n"
                "print(json.dumps({'title': 'Prompt Playlist', 'entries': ["
                "{'id': 'vid11111111', 'title': 'First', 'duration': 60.0},"
                "{'id': 'vid22222222', 'title': 'Second', 'duration': 90.0}"
                "]}))\n",
                encoding="utf-8",
            )
            ytdlp_stub.chmod(0o755)
            subprocess.run(
                [str(OMATUBE_BIN), "--queue", "https://www.youtube.com/watch?v=vid22222222&list=PLprompt"],
                env=env, check=True, stdout=subprocess.DEVNULL,
            )
            prompt_calls = [
                json.loads(c[3]) for c in
                [json.loads(l) for l in summon_log.read_text(encoding="utf-8").splitlines() if l.strip()]
                if len(c) >= 4 and json.loads(c[3]).get("mode") == "playlist-prompt"
            ]
            self.assertEqual(len(prompt_calls), 1)
            self.assertTrue(prompt_calls[0]["selectionFile"].startswith("/tmp/omatube-prompt-"))
            self.assertTrue(prompt_calls[0]["doneFile"].startswith("/tmp/omatube-prompt-"))

            # `--` stops option parsing so dash-prefixed arguments are treated positionally
            res_dash = subprocess.run(
                [str(OMATUBE_BIN), "--dry-run", "--queue", "--", "-not-a-flag"],
                env=env, capture_output=True, text=True, check=True,
            )
            self.assertIn("IGNORED: Clipboard does not contain a URL", res_dash.stdout)
            q_prompt = None
            for _ in range(40):
                q_prompt = json.loads(subprocess.check_output([str(OMATUBE_BIN), "queue", "list", "--json"], env=env, text=True))
                pl_nodes = [n for n in q_prompt["nodes"] if n["kind"] == "playlist"]
                if pl_nodes and not pl_nodes[0].get("expanding", False) and len(pl_nodes[0]["items"]) == 2:
                    break
                time.sleep(0.05)
            pl_nodes = [n for n in q_prompt["nodes"] if n["kind"] == "playlist"]
            self.assertEqual(len(pl_nodes), 1)
            self.assertEqual(len(pl_nodes[0]["items"]), 2)
            self.assertEqual(pl_nodes[0]["current_index"], 1)



if __name__ == "__main__":
    unittest.main()
