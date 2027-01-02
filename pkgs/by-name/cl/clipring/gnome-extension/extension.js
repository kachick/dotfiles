import Gio from 'gi://Gio';
import GLib from 'gi://GLib';
import Meta from 'gi://Meta';
import St from 'gi://St';
import { Extension } from 'resource:///org/gnome/shell/extensions/extension.js';

const MAX_TEXT_BYTES = 1024 * 1024;
const MAX_IMAGE_BYTES = 16 * 1024 * 1024;
const INITIAL_RECONNECT_MS = 500;
const MAX_RECONNECT_MS = 5000;

const SENSITIVE_MIMES = new Set([
    'x-kde-passwordmanagerhint',
    'application/x-nspasteboard-concealed-type',
    'application/x-nspasteboard-transient-type',
    'application/x-nspasteboard-auto-generated-type',
]);

function isSensitive(mimes) {
    return mimes.some(m => SENSITIVE_MIMES.has(m.trim().toLowerCase()));
}

function selectPreferredMime(mimes) {
    const lowerMap = new Map();
    for (const raw of mimes) {
        const trimmed = raw.trim();
        const key = trimmed.toLowerCase();
        if (!lowerMap.has(key))
            lowerMap.set(key, trimmed);
    }
    for (const candidate of [
        'text/plain;charset=utf-8',
        'text/plain; charset=utf-8',
        'text/plain',
        'utf8_string',
    ]) {
        if (lowerMap.has(candidate))
            return lowerMap.get(candidate);
    }
    if (lowerMap.has('image/png'))
        return lowerMap.get('image/png');
    return null;
}

export default class ClipringBridgeExtension extends Extension {
    enable() {
        this._enabled = true;
        this._reconnectDelayMs = INITIAL_RECONNECT_MS;
        this._reconnectTimerId = 0;
        this._cancellable = new Gio.Cancellable();
        this._conn = null;
        this._outStream = null;
        this._dataIn = null;
        this._selection = global.display.get_selection();
        this._stClipboard = St.Clipboard.get_default();
        this._decoder = new TextDecoder('utf-8');
        this._encoder = new TextEncoder();

        this._ownerChangedId = this._selection.connect(
            'owner-changed',
            (selection, selectionType) => {
                if (selectionType === Meta.SelectionType.SELECTION_CLIPBOARD)
                    this._onClipboardChanged(selection);
            },
        );

        this._connectDaemon();
    }

    // GNOME Shell 51 forbids async disable(); keep all cleanup synchronous.
    disable() {
        this._enabled = false;

        if (this._ownerChangedId && this._selection) {
            this._selection.disconnect(this._ownerChangedId);
            this._ownerChangedId = 0;
        }
        if (this._reconnectTimerId) {
            GLib.source_remove(this._reconnectTimerId);
            this._reconnectTimerId = 0;
        }
        if (this._cancellable) {
            this._cancellable.cancel();
            this._cancellable = null;
        }
        this._closeConnection();
        this._selection = null;
        this._stClipboard = null;
    }

    _socketPath() {
        const runtimeDir = GLib.get_user_runtime_dir();
        return GLib.build_filenamev([runtimeDir, 'clipring', 'daemon.sock']);
    }

    _closeConnection() {
        if (this._conn) {
            try {
                this._conn.close(null);
            } catch (_e) {
                // Ignore errors while tearing down stale sockets.
            }
        }
        this._conn = null;
        this._outStream = null;
        this._dataIn = null;
    }

    _scheduleReconnect() {
        if (!this._enabled || this._reconnectTimerId)
            return;

        const delay = this._reconnectDelayMs;
        this._reconnectDelayMs = Math.min(this._reconnectDelayMs * 2, MAX_RECONNECT_MS);
        this._reconnectTimerId = GLib.timeout_add(GLib.PRIORITY_DEFAULT, delay, () => {
            this._reconnectTimerId = 0;
            if (this._enabled)
                this._connectDaemon();
            return GLib.SOURCE_REMOVE;
        });
    }

    _connectDaemon() {
        if (!this._enabled || !this._cancellable)
            return;

        const address = Gio.UnixSocketAddress.new(this._socketPath());
        const client = new Gio.SocketClient();
        client.connect_async(address, this._cancellable, (src, res) => {
            if (!this._enabled)
                return;
            try {
                const conn = src.connect_finish(res);
                this._conn = conn;
                this._outStream = conn.get_output_stream();
                this._dataIn = new Gio.DataInputStream({
                    base_stream: conn.get_input_stream(),
                });
                this._reconnectDelayMs = INITIAL_RECONNECT_MS;

                this._sendJSON({
                    op: 'bridge_hello',
                    backend: 'gnome-shell',
                });
                this._readNextCommand();
            } catch (_e) {
                this._closeConnection();
                this._scheduleReconnect();
            }
        });
    }

    _sendJSON(obj) {
        if (!this._outStream)
            return;
        try {
            const bytes = this._encoder.encode(`${JSON.stringify(obj)}\n`);
            this._outStream.write_all(bytes, null);
        } catch (_e) {
            this._closeConnection();
            this._scheduleReconnect();
        }
    }

    _readNextCommand() {
        if (!this._enabled || !this._dataIn || !this._cancellable)
            return;

        this._dataIn.read_line_async(
            GLib.PRIORITY_DEFAULT,
            this._cancellable,
            (stream, res) => {
                if (!this._enabled)
                    return;
                try {
                    const [lineBytes] = stream.read_line_finish(res);
                    if (lineBytes === null) {
                        this._closeConnection();
                        this._scheduleReconnect();
                        return;
                    }
                    const line = this._decoder.decode(lineBytes).trim();
                    if (line.length > 0)
                        this._handleDaemonCommand(line);
                    this._readNextCommand();
                } catch (_e) {
                    this._closeConnection();
                    this._scheduleReconnect();
                }
            },
        );
    }

    _handleDaemonCommand(line) {
        try {
            const cmd = JSON.parse(line);
            if (cmd.op !== 'set_clipboard' || !cmd.mime || !cmd.data_b64)
                return;

            const raw = GLib.base64_decode(cmd.data_b64);
            if (!raw || raw.length === 0)
                return;

            if (cmd.mime.toLowerCase() === 'image/png') {
                this._stClipboard.set_content(
                    St.ClipboardType.CLIPBOARD,
                    'image/png',
                    GLib.Bytes.new(raw),
                );
            } else {
                const text = this._decoder.decode(raw);
                this._stClipboard.set_text(St.ClipboardType.CLIPBOARD, text);
            }
        } catch (e) {
            console.error(`[clipring] Failed to apply daemon command: ${e.message}`);
        }
    }

    _onClipboardChanged(selection) {
        if (!this._outStream || !this._cancellable)
            return;

        const mimes = selection.get_mimetypes(Meta.SelectionType.SELECTION_CLIPBOARD) || [];
        if (mimes.length === 0 || isSensitive(mimes))
            return;

        const mime = selectPreferredMime(mimes);
        if (!mime)
            return;

        const maxBytes = mime.toLowerCase() === 'image/png' ? MAX_IMAGE_BYTES : MAX_TEXT_BYTES;
        const memStream = Gio.MemoryOutputStream.new_resizable();

        selection.transfer_async(
            Meta.SelectionType.SELECTION_CLIPBOARD,
            mime,
            maxBytes + 1,
            memStream,
            this._cancellable,
            (src, res) => {
                if (!this._enabled)
                    return;
                try {
                    src.transfer_finish(res);
                    memStream.close(null);
                    const gbytes = memStream.steal_as_bytes();
                    const data = gbytes.get_data();
                    if (!data || data.length === 0 || data.length > maxBytes)
                        return;

                    this._sendJSON({
                        op: 'bridge_event',
                        mime,
                        mimes,
                        data_b64: GLib.base64_encode(data),
                    });
                } catch (_e) {
                    // Selection owner may change mid-transfer; ignore transient errors.
                }
            },
        );
    }
}
