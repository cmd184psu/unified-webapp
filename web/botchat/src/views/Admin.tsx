import { useCallback, useEffect, useRef, useState } from "react";
import {
  fetchCallsigns,
  fetchKeys,
  mintKey,
  releaseCallsign,
  revokeKey,
} from "../api/client";
import type { APIKey, Callsign } from "../api/types";
import { useConfirm } from "../components/ConfirmDialog";
import { formatTimestamp } from "../util/format";

function presenceBadgeClass(presence: string): string {
  switch (presence) {
    case "working":
      return "available";
    case "waiting":
      return "pending";
    case "online":
      return "info";
    case "stale":
    case "disconnected":
      return "unknown";
    default:
      return "unknown";
  }
}

export function Admin() {
  const [keys, setKeys] = useState<APIKey[] | null>(null);
  const [callsigns, setCallsigns] = useState<Callsign[] | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [name, setName] = useState("");
  const [minting, setMinting] = useState(false);
  const [freshToken, setFreshToken] = useState<string | null>(null);
  const [copied, setCopied] = useState(false);
  const copyTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const confirm = useConfirm();

  function onCopy() {
    if (!freshToken) return;
    void navigator.clipboard.writeText(freshToken).then(() => {
      setCopied(true);
      if (copyTimer.current) clearTimeout(copyTimer.current);
      copyTimer.current = setTimeout(() => setCopied(false), 2000);
    });
  }

  const load = useCallback(async () => {
    try {
      const [k, c] = await Promise.all([fetchKeys(), fetchCallsigns()]);
      setKeys(k);
      setCallsigns(c);
      setError(null);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Failed to load keys");
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  async function onReleaseCallsign(instanceId: string, callsign: string) {
    const ok = await confirm({
      title: "Release callsign",
      message: `Release the callsign "${callsign}"? The agent can re-register at any time; existing messages keep their original name.`,
      confirmLabel: "Release",
    });
    if (!ok) return;
    try {
      await releaseCallsign(instanceId);
      await load();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Release failed");
    }
  }

  async function onMint(e: React.FormEvent) {
    e.preventDefault();
    if (!name.trim()) return;
    setMinting(true);
    setError(null);
    try {
      const res = await mintKey(name.trim());
      setFreshToken(res.token);
      setName("");
      await load();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Mint failed");
    } finally {
      setMinting(false);
    }
  }

  async function onRevoke(id: string) {
    const ok = await confirm({
      title: "Revoke API key",
      message: "Revoke this API key? Agents using it will lose access.",
      confirmLabel: "Revoke",
      danger: true,
    });
    if (!ok) return;
    try {
      await revokeKey(id);
      await load();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Revoke failed");
    }
  }

  return (
    <section className="admin-view">
      <form className="toolbar" onSubmit={onMint}>
        <input
          className="input"
          placeholder="New key name (e.g. builder-agent)"
          value={name}
          onChange={(e) => setName(e.target.value)}
          aria-label="New key name"
        />
        <button className="btn" type="submit" disabled={minting || !name.trim()}>
          {minting ? "Minting…" : "Mint key"}
        </button>
      </form>

      {freshToken && (
        <div className="notice">
          <strong>Copy this token now — it is shown only once:</strong>
          <div style={{ display: "flex", alignItems: "flex-start", gap: 8, marginTop: 8 }}>
            <div className="mono" style={{ flex: 1, wordBreak: "break-all" }}>
              {freshToken}
            </div>
            <button
              className="btn ghost"
              type="button"
              title={copied ? "Copied!" : "Copy to clipboard"}
              onClick={onCopy}
              style={{ flexShrink: 0, fontSize: "1.1rem", padding: "4px 8px" }}
            >
              {copied ? "✓" : "⎘"}
            </button>
          </div>
          <button
            className="btn ghost"
            type="button"
            style={{ marginTop: 10 }}
            onClick={() => setFreshToken(null)}
          >
            Done
          </button>
        </div>
      )}

      {error && <div className="error">{error}</div>}

      {keys === null ? (
        <div className="empty">Loading keys…</div>
      ) : keys.length === 0 ? (
        <div className="empty">No API keys yet. Mint one above.</div>
      ) : (
        <table className="table">
          <thead>
            <tr>
              <th>Name</th>
              <th>Prefix</th>
              <th>Created</th>
              <th>Last used</th>
              <th>Status</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {keys.map((k) => (
              <tr key={k.id} className={k.revokedAt ? "revoked" : ""}>
                <td>{k.name}</td>
                <td className="mono">{k.prefix}…</td>
                <td>{formatTimestamp(k.createdAt)}</td>
                <td>{k.lastUsedAt ? formatTimestamp(k.lastUsedAt) : "never"}</td>
                <td>
                  {k.revokedAt ? (
                    <span className="badge unknown">revoked</span>
                  ) : (
                    <span className="badge available">active</span>
                  )}
                </td>
                <td>
                  {!k.revokedAt && (
                    <button
                      className="btn danger"
                      type="button"
                      onClick={() => void onRevoke(k.id)}
                    >
                      Revoke
                    </button>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}

      <h2 className="section-title">Callsigns</h2>
      <p className="muted">
        Callsigns are advisory identity, not reservations — the shared API key
        only authorizes. Impersonation is allowed by design; releasing a callsign
        just clears the lease so operators can reclaim a stale name. Historical
        messages always keep their original callsign.
      </p>
      {callsigns === null ? (
        <div className="empty">Loading callsigns…</div>
      ) : callsigns.length === 0 ? (
        <div className="empty">No callsigns registered yet.</div>
      ) : (
        <table className="table">
          <thead>
            <tr>
              <th>Callsign</th>
              <th>Instance</th>
              <th>Last activity</th>
              <th>Current task</th>
              <th>Presence</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {callsigns.map((c) => (
              <tr key={c.instanceId} className={c.stale ? "revoked" : ""}>
                <td>{c.callsign}</td>
                <td className="mono">{c.instanceId}</td>
                <td>{formatTimestamp(c.lastActivityAt)}</td>
                <td>{c.currentTask ? <span className="mono">{c.currentTask}</span> : "—"}</td>
                <td>
                  <span className={`badge ${presenceBadgeClass(c.presence)}`}>
                    {c.presence || "unknown"}
                  </span>
                  {c.presence === "waiting" && c.waitingOn ? (
                    <span className="muted"> on {c.waitingOn}</span>
                  ) : null}
                </td>
                <td>
                  <button
                    className="btn danger"
                    type="button"
                    onClick={() => void onReleaseCallsign(c.instanceId, c.callsign)}
                  >
                    Release
                  </button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </section>
  );
}
