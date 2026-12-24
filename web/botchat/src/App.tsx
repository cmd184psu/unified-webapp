import { useState } from "react";
import { Admin } from "./views/Admin";
import { Chat } from "./views/Chat";
import { Dashboard } from "./views/Dashboard";
import { Plans } from "./views/Plans";

type View = "chat" | "dashboard" | "plans" | "admin";

export function App() {
  const [view, setView] = useState<View>("chat");

  return (
    <div className="app-shell">
      <header className="topbar">
        <div className="brand">
          <span className="dot" />
          BotChat
        </div>
        <nav className="nav-tabs">
          <button
            className={`nav-tab${view === "chat" ? " active" : ""}`}
            type="button"
            onClick={() => setView("chat")}
          >
            Chat
          </button>
          <button
            className={`nav-tab${view === "dashboard" ? " active" : ""}`}
            type="button"
            onClick={() => setView("dashboard")}
          >
            Dashboard
          </button>
          <button
            className={`nav-tab${view === "plans" ? " active" : ""}`}
            type="button"
            onClick={() => setView("plans")}
          >
            Plans
          </button>
          <button
            className={`nav-tab${view === "admin" ? " active" : ""}`}
            type="button"
            onClick={() => setView("admin")}
          >
            Admin
          </button>
          <a
            className="nav-tab"
            href="/docs"
            target="_blank"
            rel="noreferrer"
          >
            Docs
          </a>
        </nav>
        <span className="spacer" />
        <div id="shell-actions" className="shell-actions" />
      </header>

      {view === "chat" ? (
        <Chat />
      ) : view === "dashboard" ? (
        <Dashboard />
      ) : view === "plans" ? (
        <Plans />
      ) : (
        <Admin />
      )}
    </div>
  );
}
