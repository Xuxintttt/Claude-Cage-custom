import errno
import importlib.util
import json
import os
from pathlib import Path
import shutil
import sys
import tempfile
import threading
import time
import unittest
from unittest import mock


def load(name, filename):
    spec = importlib.util.spec_from_file_location(name, Path(__file__).with_name(filename))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


downloads = load('downloads', 'desktop-downloads.py')
copy = load('copy_download', 'save-download.py')


@unittest.skipUnless(sys.platform == 'linux', 'inotify is supplied by the Linux guest')
class DesktopDownloadsTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.workspace = self.root / 'shared'
        self.workspace.mkdir()
        self.finished = threading.Event()
        self.manager = downloads.Downloads(self.root / 'private', str(self.workspace), copy.copy_to_workspace)
        self.addCleanup(self.manager.close)
        original = self.manager.persist
        def persist():
            original()
            if self.manager.records and list(self.manager.records.values())[-1]['state'] in ('saved', 'failed', 'canceled'):
                self.finished.set()
        self.manager.persist = persist

    def wait(self):
        self.assertTrue(self.finished.wait(5), self.manager.snapshot())
        return self.manager.snapshot()[0]

    def test_chromium_partial_is_not_published_until_final_rename(self):
        target = Path(self.manager.begin('视频 #+%.mp4'))
        target.write_bytes(b'')  # Chromium reserves the destination first.
        temporary = target.with_name(target.name + '.crdownload')
        temporary.write_bytes(b'partial')
        self.assertFalse(self.finished.wait(.1))
        self.assertEqual(self.manager.snapshot()[0]['state'], 'downloading')
        self.assertFalse((self.workspace / 'Downloads').exists())
        with temporary.open('ab') as output:
            output.write(b' complete')
        temporary.rename(target)
        item = self.wait()
        self.assertEqual(item['state'], 'saved')
        self.assertEqual(Path(item['path']).read_bytes(), b'partial complete')

    def test_direct_export_waits_for_close_and_preserves_existing_file(self):
        (self.workspace / 'Downloads').mkdir()
        (self.workspace / 'Downloads' / 'video.mp4').write_bytes(b'original')
        target = Path(self.manager.begin('video.mp4'))
        with target.open('wb') as output:
            output.write(b'export')
            output.flush()
            self.assertFalse(self.finished.wait(.1))
        item = self.wait()
        self.assertEqual(item['name'], 'video (1).mp4')
        self.assertEqual(Path(item['path']).read_bytes(), b'export')
        self.assertEqual((self.workspace / 'Downloads' / 'video.mp4').read_bytes(), b'original')
        self.assertEqual(self.manager.host_visible_path(str(target)), item['path'])
        self.assertEqual(self.manager.host_visible_path(str(target.parent)), str(Path(item['path']).parent))
        self.assertEqual(self.manager.host_visible_path('/etc/passwd'), '/etc/passwd')

    def test_cancel_discards_partial_and_empty_download_completes_by_rename(self):
        target = Path(self.manager.begin('canceled.mp4'))
        temporary = target.with_name(target.name + '.crdownload')
        temporary.write_bytes(b'partial')
        temporary.unlink()
        self.assertEqual(self.wait()['state'], 'canceled')
        self.assertFalse((self.workspace / 'Downloads').exists())
        self.finished.clear()
        target = Path(self.manager.begin('empty.txt'))
        temporary = target.with_name(target.name + '.crdownload')
        temporary.write_bytes(b'')
        temporary.rename(target)
        item = self.wait()
        self.assertEqual(item['state'], 'saved')
        self.assertEqual(Path(item['path']).read_bytes(), b'')

    def test_rename_while_open_waits_for_remaining_writes_and_close(self):
        # Electron/Chromium renames an active Unconfirmed download into the
        # SaveFile destination while keeping its file descriptor open for
        # writing. Neither a 0-byte prefix nor a partial prefix may be published.
        staging = self.root / 'unconfirmed'
        staging.mkdir()
        for label, prefix in (('empty-prefix', b''), ('partial-prefix', b'A' * (2 * 65536))):
            with self.subTest(label=label):
                self.finished.clear()
                target = Path(self.manager.begin(f'{label}.mp4'))
                temp = staging / f'Unconfirmed-{label}.crdownload'
                remaining = bytes(range(256)) * 4096  # 1 MiB written after rename
                fd = os.open(temp, os.O_RDWR | os.O_CREAT | os.O_EXCL, 0o600)
                try:
                    if prefix:
                        os.write(fd, prefix)
                    os.rename(temp, target)
                    self.assertFalse(self.finished.wait(.15))
                    self.assertEqual(self.manager.snapshot()[0]['state'], 'downloading')
                    self.assertFalse((self.workspace / 'Downloads' / target.name).exists())
                    for offset in range(0, len(remaining), 65536):
                        os.write(fd, remaining[offset:offset + 65536])
                    self.assertFalse(self.finished.wait(.1))
                finally:
                    os.close(fd)
                item = self.wait()
                expected = prefix + remaining
                self.assertEqual(item['state'], 'saved')
                self.assertEqual(item['receivedBytes'], len(expected))
                self.assertEqual(Path(item['path']).read_bytes(), expected)

    def test_rename_while_open_without_further_writes_completes_on_close(self):
        staging = self.root / 'unconfirmed-complete'
        staging.mkdir()
        target = Path(self.manager.begin('already-written.mp4'))
        temp = staging / 'Unconfirmed.crdownload'
        payload = b'complete-before-rename'
        fd = os.open(temp, os.O_RDWR | os.O_CREAT | os.O_EXCL, 0o600)
        try:
            os.write(fd, payload)
            os.rename(temp, target)
            self.assertFalse(self.finished.wait(.15))
        finally:
            os.close(fd)
        item = self.wait()
        self.assertEqual(item['state'], 'saved')
        self.assertEqual(Path(item['path']).read_bytes(), payload)

    def test_rename_while_open_canceled_by_unlink_marks_canceled(self):
        staging = self.root / 'unconfirmed-cancel'
        staging.mkdir()
        target = Path(self.manager.begin('aborted.mp4'))
        temp = staging / 'Unconfirmed.crdownload'
        fd = os.open(temp, os.O_RDWR | os.O_CREAT | os.O_EXCL, 0o600)
        try:
            os.write(fd, b'partial')
            os.rename(temp, target)
            self.assertFalse(self.finished.wait(.1))
            target.unlink()
        finally:
            os.close(fd)
        item = self.wait()
        self.assertEqual(item['state'], 'canceled')
        self.assertFalse((self.workspace / 'Downloads').exists())

    def test_proc_fallback_detects_open_writer_when_leases_unavailable(self):
        path = self.root / 'fallback.mp4'
        fd = os.open(path, os.O_RDWR | os.O_CREAT | os.O_EXCL, 0o600)
        try:
            with mock.patch.object(downloads.fcntl, 'fcntl', side_effect=OSError(errno.EOPNOTSUPP, 'unsupported')):
                self.assertEqual(downloads.target_writer_state(path), 'open')
        finally:
            os.close(fd)
        with mock.patch.object(downloads.fcntl, 'fcntl', side_effect=OSError(errno.EOPNOTSUPP, 'unsupported')):
            self.assertEqual(downloads.target_writer_state(path), 'closed')

    def test_failed_copy_can_retry_after_restart_but_incomplete_cannot(self):
        def fail(*args):
            raise OSError('test disk full')
        self.manager.copier = fail
        target = Path(self.manager.begin('retry.mp4'))
        target.write_bytes(bytes(range(256)) * 1024)
        item = self.wait()
        self.assertEqual(item['state'], 'failed')
        self.assertTrue(item['retryable'])
        restored = downloads.Downloads(self.manager.directory, str(self.workspace), copy.copy_to_workspace)
        restored.save(restored.records[item['id']])
        self.assertEqual(restored.snapshot()[0]['state'], 'saved')
        self.assertEqual(Path(restored.snapshot()[0]['path']).read_bytes(), target.read_bytes())
        # A crash while Chromium is still writing must never promote partial data.
        records = json.loads(restored.manifest.read_text())
        records[0].update(state='downloading', complete=False)
        restored.manifest.write_text(json.dumps(records))
        interrupted = downloads.Downloads(self.manager.directory, str(self.workspace), copy.copy_to_workspace)
        self.assertFalse(interrupted.snapshot()[0]['retryable'])
        with self.assertRaises(ValueError): interrupted.retry(item['id'])

    def test_invalid_names_and_symlinks_never_copy_arbitrary_files(self):
        for name in ['', '..', '../secret', 'a/b', 'a\\b', 'a\x00b', 'a\nb']:
            with self.assertRaises(ValueError): self.manager.begin(name)
        secret = self.root / 'secret'
        secret.write_bytes(b'private')
        target = Path(self.manager.begin('link.mp4'))
        temporary = target.with_name('link.tmp')
        temporary.symlink_to(secret)
        temporary.rename(target)
        self.assertEqual(self.wait()['state'], 'failed')
        self.assertFalse((self.workspace / 'Downloads').exists())

    def wait_worker(self, key):
        deadline = time.monotonic() + 3
        while key in self.manager._workers and time.monotonic() < deadline:
            time.sleep(.01)
        self.assertNotIn(key, self.manager._workers)

    def test_unused_save_request_is_not_a_download_and_can_be_stopped(self):
        target = Path(self.manager.begin('unused.txt'))
        item = self.manager.snapshot()[0]
        self.assertEqual(item['state'], 'awaiting_file')
        self.assertTrue(item['canStopWaiting'])
        self.assertFalse(item['canDismiss'])
        self.manager.stop_waiting(item['id'])
        self.assertEqual(self.manager.snapshot()[0]['state'], 'canceled')
        self.wait_worker(item['id'])
        # A late application write is retained, never falsely exported as complete.
        target.write_bytes(b'late writer')
        self.manager.dismiss(item['id'])
        self.assertEqual(self.manager.snapshot(), [])
        self.assertEqual(target.read_bytes(), b'late writer')
        self.assertFalse((self.workspace / 'Downloads').exists())

    def test_empty_request_expires_but_never_becomes_network_failure(self):
        with mock.patch.object(downloads, 'WAIT_FOR_FILE_TIMEOUT', .05):
            target = Path(self.manager.begin('unused.txt'))
            item = self.wait()
            self.assertEqual(item['state'], 'canceled')
            self.assertIn('应用未写入', item['error'])
            self.assertFalse(target.exists())

    def test_unrelated_downloads_events_do_not_prevent_request_timeout(self):
        home = self.root / 'chatter-home'
        home.mkdir()
        self.manager.home_dir = home
        self.manager.user_downloads_dir = home / 'Downloads'
        stopped = threading.Event()
        def chatter():
            unrelated = self.manager.user_downloads_dir / 'unrelated.txt'
            while not stopped.is_set():
                unrelated.write_bytes(b'unrelated writes')
                stopped.wait(.005)
        with mock.patch.object(downloads, 'WAIT_FOR_FILE_TIMEOUT', .05):
            target = Path(self.manager.begin('unused.txt', current_folder=str(self.manager.user_downloads_dir)))
            writer = threading.Thread(target=chatter)
            writer.start()
            try:
                self.assertTrue(self.finished.wait(.8), 'unrelated inotify chatter kept the request alive')
                self.assertEqual(self.manager.snapshot()[0]['state'], 'canceled')
                self.assertEqual(target.read_bytes(), b'')
            finally:
                stopped.set()
                writer.join(2)

    def test_stop_waiting_refuses_an_open_writer(self):
        target = Path(self.manager.begin('busy.txt'))
        key = self.manager.snapshot()[0]['id']
        with target.open('wb') as output:
            output.write(b'complete')
            output.flush()
            with self.assertRaisesRegex(ValueError, '仍在写入'):
                self.manager.stop_waiting(key)
            with self.assertRaises(ValueError):
                self.manager.dismiss(key)
        item = self.wait()
        self.assertEqual(item['state'], 'saved')
        self.wait_worker(key)
        self.manager.dismiss(key)
        self.assertEqual(target.read_bytes(), b'complete')
        self.assertEqual(Path(item['path']).read_bytes(), b'complete')

    def test_active_copy_cannot_be_stopped_or_dismissed_and_close_joins_it(self):
        copying, release = threading.Event(), threading.Event()
        original = self.manager.copier
        def copier(*args):
            copying.set()
            if not release.wait(3):
                raise ValueError('test copy was not released')
            return original(*args)
        self.manager.copier = copier
        target = Path(self.manager.begin('copying.txt'))
        key = self.manager.snapshot()[0]['id']
        target.write_bytes(b'copy all these bytes')
        self.assertTrue(copying.wait(2))
        self.assertEqual(self.manager.snapshot()[0]['state'], 'saving')
        self.assertFalse(self.manager.snapshot()[0]['canStopWaiting'])
        self.assertFalse(self.manager.snapshot()[0]['canDismiss'])
        with self.assertRaises(ValueError):
            self.manager.stop_waiting(key)
        with self.assertRaises(ValueError):
            self.manager.dismiss(key)
        closer = threading.Thread(target=self.manager.close)
        closer.start()
        try:
            self.assertTrue(closer.is_alive())
        finally:
            release.set()
            closer.join(3)
        self.assertFalse(closer.is_alive())
        self.assertEqual(self.manager._workers, {})
        item = self.manager.snapshot()[0]
        self.assertEqual(item['state'], 'saved')
        self.assertEqual(Path(item['path']).read_bytes(), b'copy all these bytes')
        self.manager.dismiss(key)
        self.assertTrue(target.is_file())
        self.assertTrue(Path(item['path']).is_file())

    def test_close_stops_all_waiting_workers_without_removing_files(self):
        first = Path(self.manager.begin('one.txt'))
        second = Path(self.manager.begin('two.txt'))
        threads = [entry[1] for entry in self.manager._workers.values()]
        self.manager.close()
        self.assertTrue(all(not thread.is_alive() for thread in threads))
        self.assertEqual(self.manager._workers, {})
        self.assertTrue(first.parent.is_dir())
        self.assertTrue(second.parent.is_dir())
        with self.assertRaisesRegex(ValueError, '已关闭'):
            self.manager.begin('late.txt')

    def test_explicit_private_stage_reference_reuses_only_that_request(self):
        first = Path(self.manager.begin('same.txt'))
        second = Path(self.manager.begin('same.txt'))
        self.assertNotEqual(first, second)
        self.assertEqual(self.manager.begin('same.txt', current_folder=str(first.parent)), str(first))
        self.assertEqual(self.manager.begin('same.txt', current_file=str(first)), str(first))
        self.assertEqual(len(self.manager.snapshot()), 2)
        with first.open('wb') as writer:
            writer.write(b'in use')
            writer.flush()
            with self.assertRaises(ValueError):
                self.manager.begin('same.txt', current_file=str(first))

    def test_safe_download_folder_preserves_hint_without_duplicate_export(self):
        home = self.root / 'home'
        home.mkdir()
        manager = downloads.Downloads(self.root / 'other-private', str(self.workspace), copy.copy_to_workspace,
                                      home_dir=home, watch_user_downloads=True)
        self.addCleanup(manager.close)
        folder = home / 'Downloads'
        path = Path(manager.begin('目录 #%.txt', current_folder=str(folder)))
        self.assertEqual(path.parent, folder)
        self.assertEqual(path.read_bytes(), b'')
        time.sleep(.25)
        self.assertEqual(manager.snapshot()[0]['state'], 'awaiting_file')
        self.assertEqual(manager.begin(path.name, current_file=str(path)), str(path))
        self.assertEqual(len(manager.snapshot()), 1)
        path.write_bytes(b'guest export')
        deadline = time.monotonic() + 3
        while manager.snapshot()[0]['state'] != 'saved' and time.monotonic() < deadline:
            time.sleep(.01)
        self.assertEqual(manager.snapshot()[0]['state'], 'saved')
        time.sleep(.25)
        self.assertEqual(len(manager.snapshot()), 1)
        self.assertEqual(len(list((self.workspace / 'Downloads').iterdir())), 1)
        self.assertEqual(Path(manager.snapshot()[0]['path']).read_bytes(), b'guest export')
        with self.assertRaises(ValueError):
            manager.begin(path.name, current_folder=str(folder))
        self.assertEqual(path.read_bytes(), b'guest export')

    def test_suggested_paths_reject_shared_external_links_and_existing_files(self):
        home = self.root / 'safe-home'
        folder = home / 'Downloads'
        folder.mkdir(parents=True)
        manager = downloads.Downloads(self.root / 'safe-private', str(self.workspace), copy.copy_to_workspace, home_dir=home)
        self.addCleanup(manager.close)
        for candidate in (self.workspace, self.root, folder / '..', home / '.ssh', manager.directory):
            with self.subTest(candidate=str(candidate)), self.assertRaises((ValueError, OSError)):
                manager.begin('file.txt', current_folder=str(candidate))
        existing = folder / 'file.txt'
        existing.write_bytes(b'keep')
        with self.assertRaises(ValueError):
            manager.begin('file.txt', current_file=str(existing))
        self.assertEqual(existing.read_bytes(), b'keep')
        existing.unlink()
        folder.rmdir()
        folder.symlink_to(self.workspace, target_is_directory=True)
        with self.assertRaises((ValueError, OSError)):
            manager.begin('escape.txt', current_folder=str(folder))
        self.assertFalse((self.workspace / 'escape.txt').exists())
        self.assertEqual(manager.snapshot(), [])

    def test_restart_reclassifies_legacy_empty_waits_without_touching_files(self):
        target = Path(self.manager.begin('legacy.txt'))
        self.manager.close()
        records = json.loads(self.manager.manifest.read_text())
        records[0].update(state='failed', error='长时间未收到完整文件，请从原应用重新下载')
        self.manager.manifest.write_text(json.dumps(records))
        restored = downloads.Downloads(self.manager.directory, str(self.workspace), copy.copy_to_workspace)
        self.addCleanup(restored.close)
        self.assertEqual(restored.snapshot()[0]['state'], 'canceled')
        self.assertIn('未收到文件', restored.snapshot()[0]['error'])
        self.assertTrue(target.parent.is_dir())
        target.parent.rmdir()
        restored.dismiss(restored.snapshot()[0]['id'])
        self.assertEqual(restored.snapshot(), [])

    def test_restart_does_not_classify_a_partial_download_as_an_empty_request(self):
        target = Path(self.manager.begin('partial.txt'))
        temporary = target.with_name(target.name + '.crdownload')
        temporary.write_bytes(b'keep these partial bytes')
        deadline = time.monotonic() + 2
        while self.manager.snapshot()[0]['state'] == 'awaiting_file' and time.monotonic() < deadline:
            time.sleep(.01)
        self.manager.close()
        restored = downloads.Downloads(self.manager.directory, str(self.workspace), copy.copy_to_workspace)
        self.addCleanup(restored.close)
        item = restored.snapshot()[0]
        self.assertEqual(item['state'], 'failed')
        self.assertIn('跟踪或保存被中断', item['error'])
        self.assertFalse(item['retryable'])
        restored.dismiss(item['id'])
        self.assertEqual(temporary.read_bytes(), b'keep these partial bytes')

    @unittest.skipUnless(os.environ.get('DBUS_SESSION_BUS_ADDRESS'), 'run under dbus-run-session')
    def test_real_portal_savefile_response_and_cancel_openfile(self):
        import gi
        gi.require_version('Gio', '2.0')
        from gi.repository import Gio, GLib
        files = load('desktop_files', 'desktop-files.py')
        broker = files.Broker(self.root / 'uploads', downloads=self.manager)
        portal = files.Portal(broker)
        broker.deliver = portal.deliver
        threading.Thread(target=portal.run, daemon=True).start()
        client = Gio.DBusConnection.new_for_address_sync(os.environ['DBUS_SESSION_BUS_ADDRESS'],
            Gio.DBusConnectionFlags.AUTHENTICATION_CLIENT | Gio.DBusConnectionFlags.MESSAGE_BUS_CONNECTION, None, None)
        responses, received = [], threading.Event()
        def response(_connection, _sender, _path, _interface, _signal, parameters):
            responses.append(parameters.unpack())
            received.set()
        client.signal_subscribe(None, 'org.freedesktop.portal.Request', 'Response', None, None,
                                Gio.DBusSignalFlags.NONE, response)
        result = client.call_sync('org.freedesktop.portal.Desktop', files.ROOT, files.PORTAL, 'SaveFile',
            GLib.Variant('(ssa{sv})', ('', '保存视频', {'current_name': GLib.Variant('s', '真实视频.mp4'),
                                                     'handle_token': GLib.Variant('s', 'save_probe')})),
            GLib.VariantType.new('(o)'), Gio.DBusCallFlags.NONE, 5000, None)
        self.assertTrue(result.unpack()[0].endswith('/save_probe'))
        self.assertTrue(received.wait(5))
        self.assertEqual(responses[0][0], 0)
        from urllib.parse import unquote, urlsplit
        target = Path(unquote(urlsplit(responses[0][1]['uris'][0]).path))
        target.write_bytes(b'real dbus export')
        self.assertEqual(Path(self.wait()['path']).read_bytes(), b'real dbus export')
        # Strict offline caller: preserve an explicitly suggested safe folder,
        # including byte-array encoding, and reuse only the returned exact path.
        safe_home = self.root / 'portal-home'
        safe_home.mkdir()
        self.manager.home_dir = safe_home
        self.manager.user_downloads_dir = safe_home / 'Downloads'
        received.clear()
        self.finished.clear()
        suggested = self.manager.user_downloads_dir / '路径 #%.txt'
        client.call_sync('org.freedesktop.portal.Desktop', files.ROOT, files.PORTAL, 'SaveFile',
            GLib.Variant('(ssa{sv})', ('', '保存到原目录', {
                'current_name': GLib.Variant('s', suggested.name),
                'current_folder': GLib.Variant('ay', list(os.fsencode(suggested.parent) + b'\0')),
                'handle_token': GLib.Variant('s', 'folder_probe')})),
            GLib.VariantType.new('(o)'), Gio.DBusCallFlags.NONE, 5000, None)
        self.assertTrue(received.wait(5))
        chosen = Path(unquote(urlsplit(responses[-1][1]['uris'][0]).path))
        self.assertEqual(chosen, suggested, 'a caller may reject a silently steered parent directory')
        self.assertEqual(self.manager.snapshot()[0]['state'], 'awaiting_file')
        before = len(self.manager.snapshot())
        received.clear()
        client.call_sync('org.freedesktop.portal.Desktop', files.ROOT, files.PORTAL, 'SaveFile',
            GLib.Variant('(ssa{sv})', ('', '使用明确的保存路径', {
                'current_file': GLib.Variant('ay', list(os.fsencode(chosen) + b'\0')),
                'handle_token': GLib.Variant('s', 'file_probe')})),
            GLib.VariantType.new('(o)'), Gio.DBusCallFlags.NONE, 5000, None)
        self.assertTrue(received.wait(5))
        self.assertEqual(Path(unquote(urlsplit(responses[-1][1]['uris'][0]).path)), chosen)
        self.assertEqual(len(self.manager.snapshot()), before)
        chosen.write_bytes(b'preserved guest folder')
        self.assertEqual(Path(self.wait()['path']).read_bytes(), b'preserved guest folder')
        # Invalid or wrongly typed hints fail before creating any download or
        # portal request. They must never silently select a different directory.
        before = len(self.manager.snapshot())
        bad_values = [GLib.Variant('s', str(suggested.parent))]
        for raw in (b'', b'\0', b'/tmp/no-terminator', b'/tmp/a\0extra\0', b'relative\0', b'/tmp/../escape\0'):
            bad_values.append(GLib.Variant('ay', list(raw)))
        for index, value in enumerate(bad_values):
            with self.subTest(hint=index), self.assertRaises(GLib.Error):
                client.call_sync('org.freedesktop.portal.Desktop', files.ROOT, files.PORTAL, 'SaveFile',
                    GLib.Variant('(ssa{sv})', ('', 'invalid path', {
                        'current_name': GLib.Variant('s', 'invalid.txt'),
                        'current_folder': value,
                        'handle_token': GLib.Variant('s', f'invalid_{index}')})),
                    GLib.VariantType.new('(o)'), Gio.DBusCallFlags.NONE, 5000, None)
        self.assertEqual(len(self.manager.snapshot()), before)
        self.assertEqual(broker.requests, {})
        received.clear()
        client.call_sync('org.freedesktop.portal.Desktop', files.ROOT, files.PORTAL, 'OpenFile',
            GLib.Variant('(ssa{sv})', ('', '打开文件', {'handle_token': GLib.Variant('s', 'open_probe')})),
            GLib.VariantType.new('(o)'), Gio.DBusCallFlags.NONE, 5000, None)
        request = broker.snapshot()['uploads'][0]
        broker.cancel(request['id'])
        self.assertTrue(received.wait(5))
        self.assertEqual(responses[-1][0], 1)

        if os.environ.get('CAGE_TEST_CHROMIUM'):
            # Real Chromium uses the same portal backend as Electron. Do not set
            # CDP download behavior: it would bypass the broken SaveFile entry.
            from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
            import subprocess
            payload = bytes(range(256)) * 8192
            class DownloadHandler(BaseHTTPRequestHandler):
                def log_message(self, *_): pass
                def do_GET(self):
                    self.send_response(200)
                    self.send_header('Content-Type', 'video/mp4')
                    self.send_header('Content-Disposition', 'attachment; filename="chromium-video.mp4"')
                    self.send_header('Content-Length', str(len(payload)))
                    self.end_headers()
                    self.wfile.write(payload)
            server = ThreadingHTTPServer(('127.0.0.1', 0), DownloadHandler)
            threading.Thread(target=server.serve_forever, daemon=True).start()
            profile = self.root / 'chromium'
            (profile / 'Default').mkdir(parents=True)
            (profile / 'Default/Preferences').write_text(json.dumps({'download': {'prompt_for_download': True}}))
            self.finished.clear()
            log = (self.root / 'chromium.log').open('w+')
            process = subprocess.Popen(['/usr/bin/chromium', f'--user-data-dir={profile}', '--no-first-run',
                '--no-default-browser-check', '--disable-background-networking', '--disable-gpu', '--password-store=basic',
                '--xdg-portal-required-version=3', f'http://127.0.0.1:{server.server_port}/video'],
                env={**os.environ, 'GTK_USE_PORTAL': '1'}, stdout=log, stderr=log)
            try:
                if not self.finished.wait(20):
                    log.seek(0)
                    self.fail('Chromium SaveFile did not complete: ' + log.read()[-3000:])
                item = self.manager.snapshot()[0]
                self.assertEqual(item['name'], 'chromium-video.mp4')
                self.assertEqual(item['state'], 'saved', item)
                self.assertEqual(Path(item['path']).read_bytes(), payload)
            finally:
                process.terminate()
                try: process.wait(timeout=5)
                except subprocess.TimeoutExpired: process.kill(); process.wait()
                log.close()
                server.shutdown()
                server.server_close()


class DesktopDownloadsDirectoryTests(unittest.TestCase):
    def test_downloads_directory_isolates_account_desktop_instances(self):
        base = Path.home() / '.local/share/workbench/desktop-downloads'
        account_id = 'a' * 24
        self.assertEqual(downloads.downloads_directory(None), base)
        self.assertEqual(downloads.downloads_directory('/run/desktop-session'), base)
        self.assertEqual(downloads.downloads_directory(f'/run/desktop-{account_id}'), base / f'desktop-{account_id}')
        self.assertEqual(downloads.downloads_directory('/run/desktop-not-valid'), base)

    def test_user_home_downloads_export_on_reveal_and_reject_hidden_or_symlinks(self):
        root = Path(tempfile.mkdtemp(prefix='cage-user-dl-'))
        self.addCleanup(shutil.rmtree, root, True)
        home = root / 'home'
        user_downloads = home / 'Downloads'
        user_downloads.mkdir(parents=True)
        workspace = root / 'workspace'
        workspace.mkdir()
        manager = downloads.Downloads(root / 'private', str(workspace), copy.copy_to_workspace, home_dir=home)
        self.addCleanup(manager.close)

        # Empty $HOME/Downloads directory opens the host Downloads transfer directory.
        empty_dir = manager.resolve_open(str(user_downloads))
        self.assertEqual(empty_dir['path'], str(workspace / 'Downloads'))
        self.assertTrue(empty_dir['directory'])
        self.assertTrue((workspace / 'Downloads').is_dir())

        # Direct download placed in $HOME/Downloads (without SaveFile portal) exports on demand.
        ppt = user_downloads / '季度汇报.pptx'
        ppt.write_bytes(b'ppt-v1')
        first = manager.resolve_open(str(ppt))
        self.assertIn('download_id', first)
        self.assertFalse(first['directory'])
        self.assertEqual(Path(first['path']).read_bytes(), b'ppt-v1')
        snap = manager.snapshot()[0]
        self.assertEqual(snap['id'], first['download_id'])
        self.assertIs(snap['autoPrompt'], False)
        self.assertNotIn('sourcePath', snap)
        self.assertNotIn('sourceStat', snap)

        # Repeated Show in Folder reuses the same download record without duplicating files.
        second = manager.resolve_open(str(ppt))
        self.assertEqual(second['download_id'], first['download_id'])
        self.assertEqual(second['path'], first['path'])
        self.assertEqual(len(list((workspace / 'Downloads').iterdir())), 1)

        # Opening $HOME/Downloads now associates with the published download.
        folder = manager.resolve_open(str(user_downloads))
        self.assertEqual(folder['download_id'], first['download_id'])
        self.assertTrue(folder['directory'])

        # Updating the file on disk publishes the new content under a new download_id.
        ppt.write_bytes(b'ppt-v2-updated')
        third = manager.resolve_open(str(ppt))
        self.assertNotEqual(third['download_id'], first['download_id'])
        self.assertEqual(Path(third['path']).read_bytes(), b'ppt-v2-updated')

        # Sensitive dotfiles, symlinks, and paths outside $HOME are never exported.
        ssh_dir = home / '.ssh'
        ssh_dir.mkdir()
        secret_key = ssh_dir / 'id_ed25519'
        secret_key.write_bytes(b'private-key')
        self.assertEqual(manager.resolve_open(str(secret_key)), {'path': str(secret_key)})

        outside = root / 'outside.txt'
        outside.write_bytes(b'outside')
        link = user_downloads / 'escape.txt'
        link.symlink_to(outside)
        self.assertEqual(manager.resolve_open(str(link)), {'path': str(link)})
        self.assertEqual(manager.resolve_open('/etc/passwd'), {'path': '/etc/passwd'})

    @unittest.skipUnless(sys.platform == 'linux', 'writer detection uses the guest kernel')
    def test_reveal_waits_for_writer_to_close(self):
        with tempfile.TemporaryDirectory() as tmp:
            home = Path(tmp) / 'home'
            folder = home / 'Downloads'
            folder.mkdir(parents=True)
            workspace = Path(tmp) / 'shared'
            workspace.mkdir()
            manager = downloads.Downloads(Path(tmp) / 'private', str(workspace), copy.copy_to_workspace, home_dir=home)
            target = folder / 'slides.pptx'
            with target.open('wb') as output:
                output.write(b'first')
                output.flush()
                with self.assertRaisesRegex(ValueError, '稍后重试'):
                    manager.resolve_open(str(target))
                self.assertEqual(manager.snapshot(), [])
                output.write(b' second')
            result = manager.resolve_open(str(target))
            self.assertEqual(Path(result['path']).read_bytes(), b'first second')

    @unittest.skipUnless(sys.platform == 'linux', 'inotify user Downloads watcher runs on Linux')
    def test_user_downloads_watcher_auto_publishes_and_deduplicates(self):
        root = Path(tempfile.mkdtemp(prefix='cage-watch-dl-'))
        self.addCleanup(shutil.rmtree, root, True)
        home = root / 'home'
        home.mkdir()
        workspace = root / 'workspace'
        workspace.mkdir()
        manager = downloads.Downloads(
            root / 'private', str(workspace), copy.copy_to_workspace,
            home_dir=home, watch_user_downloads=True,
        )
        self.addCleanup(manager.close)
        # Second instance sharing the same home skips duplicate watching via flock.
        second = downloads.Downloads(
            root / 'private-2', str(workspace), copy.copy_to_workspace,
            home_dir=home, watch_user_downloads=True,
        )
        self.addCleanup(second.close)
        self.assertIsNone(second._watcher_lock_fd)

        user_downloads = home / 'Downloads'
        # Temporary Chromium files and hidden files must be ignored.
        temp_file = user_downloads / 'deck.pptx.crdownload'
        temp_file.write_bytes(b'partial')
        hidden = user_downloads / '.hidden.pptx'
        hidden.write_bytes(b'hidden')
        # Rename into final name triggers auto-publish.
        final = user_downloads / 'deck.pptx'
        temp_file.rename(final)
        deadline = time.monotonic() + 5
        while time.monotonic() < deadline:
            snap = manager.snapshot()
            if snap and snap[0]['state'] == 'saved':
                break
            time.sleep(0.05)
        snap = manager.snapshot()
        self.assertEqual(len(snap), 1)
        self.assertEqual(snap[0]['name'], 'deck.pptx')
        self.assertNotIn('autoPrompt', snap[0])
        self.assertEqual(Path(snap[0]['path']).read_bytes(), b'partial')

        # Show in Folder reuses the auto-published download_id cleanly.
        resolved = manager.resolve_open(str(final))
        self.assertEqual(resolved['download_id'], snap[0]['id'])
        self.assertEqual(resolved['path'], snap[0]['path'])


if __name__ == '__main__':
    unittest.main()
