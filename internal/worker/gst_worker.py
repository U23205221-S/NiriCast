#!/usr/bin/env python3
import json
import os
import random
import re
import sys
import threading
import gi

gi.require_version("Gio", "2.0")
gi.require_version("GLib", "2.0")
gi.require_version("Gst", "1.0")
gi.require_version("GstSdp", "1.0")
gi.require_version("GstWebRTC", "1.0")
from gi.repository import Gio, GLib, Gst, GstSdp, GstWebRTC

Gst.init(None)


_emit_lock = threading.Lock()


def emit(payload):
    # WebRTC callbacks emit from GStreamer threads, so serialize writes to keep one event per line.
    with _emit_lock:
        sys.stdout.write(json.dumps(payload) + "\n")
        sys.stdout.flush()


def emit_portal_error(message):
    emit({"type": "error", "code": "portal_rejected", "error": message})


class PortalScreenCast:
    def __init__(self, token_path):
        self.token_path = token_path
        self.bus = Gio.bus_get_sync(Gio.BusType.SESSION, None)
        self.portal = Gio.DBusProxy.new_sync(
            self.bus,
            Gio.DBusProxyFlags.NONE,
            None,
            "org.freedesktop.portal.Desktop",
            "/org/freedesktop/portal/desktop",
            "org.freedesktop.portal.ScreenCast",
            None,
        )
        self.sender = self.bus.get_unique_name().lstrip(":").replace(".", "_")
        self.session_handle = None
        self.node_id = None
        self.pw_fd = -1

    def _load_token(self):
        try:
            if self.token_path and os.path.exists(self.token_path):
                with open(self.token_path, "r", encoding="utf-8") as f:
                    return f.read().strip()
        except Exception:
            pass
        return ""

    def _save_token(self, token):
        if not self.token_path or not token:
            return
        try:
            os.makedirs(os.path.dirname(self.token_path), exist_ok=True)
            # The token grants screen capture without a prompt, so keep it private to the user.
            fd = os.open(self.token_path, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
            os.fchmod(fd, 0o600)
            with os.fdopen(fd, "w", encoding="utf-8") as f:
                f.write(token)
        except Exception:
            pass

    def _call_request(self, method, args_variant, on_done):
        token = f"niricast_{random.randint(10000, 99999)}"
        req_path = f"/org/freedesktop/portal/desktop/request/{self.sender}/{token}"
        sub_id = None

        def on_signal(_conn, _sender, _path, _iface, _sig, params):
            nonlocal sub_id
            if sub_id is not None:
                self.bus.signal_unsubscribe(sub_id)
                sub_id = None
            response, results = params.unpack()
            on_done(response, results)

        sub_id = self.bus.signal_subscribe(
            "org.freedesktop.portal.Desktop",
            "org.freedesktop.portal.Request",
            "Response",
            req_path,
            None,
            Gio.DBusSignalFlags.NO_MATCH_RULE,
            on_signal,
        )
        self.portal.call_sync(
            method,
            args_variant(token),
            Gio.DBusCallFlags.NONE,
            -1,
            None,
        )

    def start(self, on_ready, on_closed):
        session_token = f"niricast_sess_{random.randint(10000, 99999)}"

        def after_create(code, results):
            if code != 0:
                emit_portal_error(f"CreateSession rejected ({code})")
                return
            self.session_handle = results.get("session_handle")
            self.bus.signal_subscribe(
                "org.freedesktop.portal.Desktop",
                "org.freedesktop.portal.Session",
                "Closed",
                self.session_handle,
                None,
                Gio.DBusSignalFlags.NO_MATCH_RULE,
                lambda *_args: on_closed(),
            )
            self._select_sources(on_ready)

        self._call_request(
            "CreateSession",
            lambda req_tok: GLib.Variant(
                "(a{sv})",
                (
                    {
                        "handle_token": GLib.Variant("s", req_tok),
                        "session_handle_token": GLib.Variant("s", session_token),
                    },
                ),
            ),
            after_create,
        )

    def _select_sources(self, on_ready):
        opts = {
            "types": GLib.Variant("u", 7),
            "multiple": GLib.Variant("b", False),
            "cursor_mode": GLib.Variant("u", 2),
            "persist_mode": GLib.Variant("u", 2),
        }
        saved = self._load_token()
        if saved:
            opts["restore_token"] = GLib.Variant("s", saved)

        def after_select(code, _results):
            if code != 0:
                emit_portal_error(f"SelectSources rejected ({code})")
                return
            self._start_stream(on_ready)

        self._call_request(
            "SelectSources",
            lambda req_tok: GLib.Variant(
                "(oa{sv})",
                (
                    self.session_handle,
                    {**opts, "handle_token": GLib.Variant("s", req_tok)},
                ),
            ),
            after_select,
        )

    def _start_stream(self, on_ready):
        def after_start(code, results):
            if code != 0:
                emit_portal_error(f"Start rejected ({code})")
                return
            if "restore_token" in results:
                self._save_token(results["restore_token"])
            streams = results.get("streams", [])
            if not streams:
                emit_portal_error("No PipeWire streams returned by portal")
                return
            self.node_id = int(streams[0][0])
            res, fd_list = self.portal.call_with_unix_fd_list_sync(
                "OpenPipeWireRemote",
                GLib.Variant("(oa{sv})", (self.session_handle, {})),
                Gio.DBusCallFlags.NONE,
                -1,
                None,
                None,
            )
            fd_idx = res.unpack()[0]
            self.pw_fd = fd_list.get(fd_idx)
            on_ready(self.node_id, self.pw_fd)

        self._call_request(
            "Start",
            lambda req_tok: GLib.Variant(
                "(osa{sv})",
                (
                    self.session_handle,
                    "",
                    {"handle_token": GLib.Variant("s", req_tok)},
                ),
            ),
            after_start,
        )


class WebRTCSession:
    def __init__(self, peer_id, pipeline_spec, fps=60):
        self.peer_id = peer_id
        self._last_dts = -1
        # Leave generous jitter headroom so 60 Hz PipeWire scheduling wobble never drops frames:
        # 25 ms drops every odd 60 Hz frame (~16.7 ms) while passing every even frame (~33.3 ms);
        # 12 ms caps 120/144 Hz monitors without dropping 60 Hz (~16.7 ms) frames.
        self._min_interval_ns = 25_000_000 if int(fps or 60) == 30 else 12_000_000
        # Duplicate fd= so setting the pipeline to NULL never closes the portal's master PipeWire FD.
        def _dup_match(match):
            orig_fd = int(match.group(1))
            return f"fd={os.dup(orig_fd)}"

        safe_spec = re.sub(r"\bfd=(\d+)\b", _dup_match, pipeline_spec)
        self.pipeline = Gst.parse_launch(safe_spec)
        pwsrc = self.pipeline.get_by_name("pwsrc")
        if pwsrc is not None:
            pwsrc.get_static_pad("src").add_probe(
                Gst.PadProbeType.BUFFER, self._fix_pts_and_pace
            )
        self.webrtc = self.pipeline.get_by_name("sendrecv")
        self.webrtc.connect("on-negotiation-needed", self._on_negotiation_needed)
        self.webrtc.connect("on-ice-candidate", self._on_ice_candidate)
        bus = self.pipeline.get_bus()
        bus.add_signal_watch()
        bus.connect("message::error", self._on_bus_error)

    def _fix_pts_and_pace(self, _pad, info):
        buf = info.get_buffer()
        if buf is None:
            return Gst.PadProbeReturn.OK
        # pipewiresrc sets identical PTS from PipeWire chunk headers while do-timestamp=true
        # updates DTS; copy DTS to PTS so vah264enc and h264parse emit valid PTS on all P-frames.
        if buf.dts != Gst.CLOCK_TIME_NONE:
            if self._last_dts >= 0 and (buf.dts - self._last_dts) < self._min_interval_ns:
                return Gst.PadProbeReturn.DROP
            self._last_dts = buf.dts
            buf.pts = buf.dts
        return Gst.PadProbeReturn.OK

    def start(self):
        self.pipeline.set_state(Gst.State.PLAYING)

    def stop(self):
        if self.pipeline:
            bus = self.pipeline.get_bus()
            if bus:
                bus.remove_signal_watch()
            self.pipeline.set_state(Gst.State.NULL)
            self.pipeline = None
            self.webrtc = None

    def _on_bus_error(self, _bus, msg):
        err, debug = msg.parse_error()
        emit({"type": "error", "peer_id": self.peer_id, "error": f"{err.message} ({debug})"})

    def _on_negotiation_needed(self, element):
        promise = Gst.Promise.new_with_change_func(self._on_offer_created, element, None)
        element.emit("create-offer", None, promise)

    def _on_offer_created(self, promise, element, _user_data):
        reply = promise.get_reply()
        offer = reply.get_value("offer")
        promise2 = Gst.Promise.new()
        element.emit("set-local-description", offer, promise2)
        promise2.interrupt()
        emit({"type": "offer", "peer_id": self.peer_id, "sdp": offer.sdp.as_text()})

    def _on_ice_candidate(self, _element, mline_index, candidate):
        emit(
            {
                "type": "ice",
                "peer_id": self.peer_id,
                "sdpMLineIndex": int(mline_index),
                "candidate": candidate,
            }
        )

    def handle_answer(self, sdp_text):
        res, sdp_msg = GstSdp.SDPMessage.new()
        GstSdp.sdp_message_parse_buffer(bytes(sdp_text.encode("utf-8")), sdp_msg)
        answer = GstWebRTC.WebRTCSessionDescription.new(GstWebRTC.WebRTCSDPType.ANSWER, sdp_msg)
        promise = Gst.Promise.new()
        self.webrtc.emit("set-remote-description", answer, promise)
        promise.interrupt()

    def handle_ice(self, mline_index, candidate):
        self.webrtc.emit("add-ice-candidate", int(mline_index), candidate)

    def update_bitrate(self, bitrate_kbps):
        if not self.pipeline or not bitrate_kbps or int(bitrate_kbps) <= 0:
            return
        venc = self.pipeline.get_by_name("venc")
        if venc is None:
            return
        val = int(bitrate_kbps)
        venc.set_property("bitrate", val)
        if venc.find_property("cpb-size") is not None:
            venc.set_property("cpb-size", max(1000, val // 4))


def preload_encoder(name):
    """Load the encoder plugin early: VA-API drivers can take seconds, paid by the first viewer otherwise."""
    if name:
        threading.Thread(target=Gst.ElementFactory.make, args=(name, None), daemon=True).start()


def main():
    preload_encoder(os.environ.get("NIRICAST_ENCODER"))
    token_path = os.environ.get(
        "NIRICAST_TOKEN_FILE",
        os.path.expanduser("~/.config/niricast/restore_token"),
    )
    portal = PortalScreenCast(token_path)
    peers = {}

    def on_portal_ready(node_id, pw_fd):
        emit({"type": "portal_ready", "node_id": node_id, "pw_fd": pw_fd})

    def on_portal_closed():
        # The user or the compositor ended the capture: stop, and let them decide when to share again.
        message = "screen sharing was stopped"
        for peer_id, sess in list(peers.items()):
            sess.stop()
            del peers[peer_id]
            emit({"type": "error", "peer_id": peer_id, "code": "portal_closed", "error": message})
        emit({"type": "error", "code": "portal_closed", "error": message})

    portal.start(on_portal_ready, on_portal_closed)

    def on_stdin(source, condition):
        if condition & GLib.IOCondition.HUP:
            loop.quit()
            return False
        line = source.readline()
        if not line:
            return True
        try:
            cmd = json.loads(line)
        except Exception as exc:
            emit({"type": "error", "error": f"invalid command json: {exc}"})
            return True

        ctype = cmd.get("type")
        peer_id = cmd.get("peer_id", "default")
        if ctype == "create_offer":
            for old_id, old_sess in list(peers.items()):
                old_sess.stop()
                del peers[old_id]
            spec = cmd.get("pipeline_spec")
            fps = cmd.get("fps", 60)
            try:
                sess = WebRTCSession(peer_id, spec, fps=fps)
                peers[peer_id] = sess
                sess.start()
            except Exception as exc:
                emit({"type": "error", "peer_id": peer_id, "error": str(exc)})
        elif ctype == "answer" and peer_id in peers:
            # An exception escaping this callback would make GLib drop the stdin watch for good.
            try:
                peers[peer_id].handle_answer(cmd.get("sdp", ""))
            except Exception as exc:
                emit({"type": "error", "peer_id": peer_id, "error": f"invalid answer: {exc}"})
        elif ctype == "ice" and peer_id in peers:
            try:
                peers[peer_id].handle_ice(cmd.get("sdpMLineIndex", 0), cmd.get("candidate", ""))
            except Exception as exc:
                print(f"ignored ICE candidate: {exc}", file=sys.stderr)
        elif ctype == "set_bitrate":
            kbps = cmd.get("bitrate_kbps", 0)
            for sess in list(peers.values()):
                try:
                    sess.update_bitrate(kbps)
                except Exception:
                    pass
        elif ctype == "stop_peer" and peer_id in peers:
            peers[peer_id].stop()
            del peers[peer_id]
        elif ctype == "reset_portal":
            for old_id, old_sess in list(peers.items()):
                old_sess.stop()
                del peers[old_id]
            loop.quit()
            return False
        return True

    ch = GLib.IOChannel.unix_new(sys.stdin.fileno())
    GLib.io_add_watch(ch, GLib.IOCondition.IN | GLib.IOCondition.HUP, on_stdin)

    loop = GLib.MainLoop()
    loop.run()


if __name__ == "__main__":
    main()
