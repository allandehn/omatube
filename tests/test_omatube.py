#!/usr/bin/python3
"""Headless unit and integration tests for omatube."""

import hashlib
import importlib.machinery
import importlib.util
import json
import os
import pathlib
import shutil
import socket
import subprocess
import tempfile
import time
import unittest

REPO_ROOT = pathlib.Path(__file__).resolve().parent.parent
OMATUBE_BIN = REPO_ROOT / "bin" / "omatube"
OMATUBE_SYNC_BIN = REPO_ROOT / "bin" / "omatube-sync"
LUA_SCRIPT = REPO_ROOT / "share" / "youtube-progress-sync.lua"


def load_omatube_module():
    loader = importlib.machinery.SourceFileLoader("omatube_mod", str(OMATUBE_BIN))
    spec = importlib.util.spec_from_loader("omatube_mod", loader)
    mod = importlib.util.module_from_spec(spec)
    loader.exec_module(mod)
    return mod


class TestOmatube(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.mod = load_omatube_module()

    def test_url_canonicalization_and_timestamps(self):
        norm = self.mod.normalize_youtube_url
        cases = [
            ("https://youtu.be/UIcS6PxnDnQ", ("https://www.youtube.com/watch?v=UIcS6PxnDnQ", None)),
            ("https://youtu.be/UIcS6PxnDnQ?si=abc&t=2053", ("https://www.youtube.com/watch?v=UIcS6PxnDnQ", 2053.0)),
            ("https://www.youtube.com/watch?v=UIcS6PxnDnQ&t=34m13s&feature=shared", ("https://www.youtube.com/watch?v=UIcS6PxnDnQ", 2053.0)),
            ("https://m.youtube.com/watch?v=UIcS6PxnDnQ&t=1h2m3s", ("https://www.youtube.com/watch?v=UIcS6PxnDnQ", 3723.0)),
            ("https://youtube.com/shorts/UIcS6PxnDnQ?t=0", ("https://www.youtube.com/watch?v=UIcS6PxnDnQ", 0.0)),
            ("https://www.youtube.com/live/UIcS6PxnDnQ?start=90", ("https://www.youtube.com/watch?v=UIcS6PxnDnQ", 90.0)),
            ("https://www.youtube-nocookie.com/embed/UIcS6PxnDnQ#t=1m30s", ("https://www.youtube.com/watch?v=UIcS6PxnDnQ", 90.0)),
            ("https://vimeo.com/123456", ("https://vimeo.com/123456", None)),
        ]
        for raw, expected in cases:
            with self.subTest(raw=raw):
                self.assertEqual(norm(raw), expected)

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
            self.assertIn("--ytdl-raw-options-append=cookies-from-browser=chromium+gnomekeyring", res.stdout)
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
            subprocess.run([str(OMATUBE_BIN), "remove", "--no-reload"], env=env, check=True, capture_output=True)
            self.assertFalse(lua_link.exists())
            self.assertTrue(cfg_file.exists())
            self.assertEqual(mpv_conf.read_text(encoding="utf-8"), "volume=80\n")
            self.assertEqual(input_conf.read_text(encoding="utf-8"), "SPACE cycle pause\n")
            self.assertEqual(hypr_conf.read_text(encoding="utf-8"), "-- existing user config\n")
            self.assertEqual(bindings_conf.read_text(encoding="utf-8"), "-- existing bindings\n")
            self.assertEqual((home / ".config/yt-dlp/config").read_text(encoding="utf-8"), "")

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

                old_rt = os.environ.get("XDG_RUNTIME_DIR")
                os.environ["XDG_RUNTIME_DIR"] = tmp
                try:
                    paused = self.mod.pause_running_instances()
                finally:
                    if old_rt is None:
                        os.environ.pop("XDG_RUNTIME_DIR", None)
                    else:
                        os.environ["XDG_RUNTIME_DIR"] = old_rt

                self.assertEqual(paused, 1)
                self.assertTrue(get_pause()["data"])
                self.assertFalse(stale_path.exists())
            finally:
                proc.terminate()
                try:
                    _, stderr_out = proc.communicate(timeout=3)
                except subprocess.TimeoutExpired:
                    proc.kill()
                    _, stderr_out = proc.communicate()
                self.assertNotIn("youtube-progress-sync", stderr_out)


if __name__ == "__main__":
    unittest.main()
