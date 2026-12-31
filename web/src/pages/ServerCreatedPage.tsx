import React, { useEffect, useRef, useState } from "react";
import { Link, useLocation } from "react-router-dom";
import { AppLayout } from "../components/AppLayout";
import { AsyncState } from "../components/AsyncState";
import { CopyButton } from "../components/CopyButton";
import { LocalTime } from "../components/LocalTime";
import { useApp } from "../context/AppContext";
import { usePageData } from "../hooks/usePageData";

export const ServerCreatedPage: React.FC = () => {
  const location = useLocation();
  const { t } = useApp();
  // Capture the initial query once so replacing browser history to /servers
  // never triggers a second fetch that would find the one-time result consumed.
  const initialUrlRef = useRef(`${location.pathname}${location.search}`);
  const { data, loading, error } = usePageData(initialUrlRef.current);

  const created = data?.Created;
  const [platform, setPlatform] = useState<"linux" | "windows">("linux");
  const windowsCommand = created?.WindowsInstallCommand || "";
  const hasWindowsCommand = Boolean(windowsCommand);
  const activeCommand =
    platform === "windows" && hasWindowsCommand
      ? windowsCommand
      : created?.InstallCommand || "";

  useEffect(() => {
    if (created) {
      window.history.replaceState(null, "", "/servers");
    }
  }, [created]);

  return (
    <AppLayout activeNav="servers" width="narrow">
      <AsyncState loading={loading} error={error}>
        {created && (
          <>
            <nav className="breadcrumbs" aria-label={t("Breadcrumb")}>
              <Link to="/servers">{t("Servers")}</Link>
              <span aria-hidden="true">/</span>
              <span aria-current="page">{created.DisplayName}</span>
            </nav>

            <section className="result-card">
              <div className="result-card__success" aria-hidden="true">
                <svg viewBox="0 0 24 24">
                  <path d="m7 12 3 3 7-7" />
                </svg>
              </div>
              <p className="eyebrow">{t("Enrollment ready")}</p>
              <h1>{t("Install")} {created.DisplayName}</h1>
              <p className="result-card__lead">
                {platform === "windows" && hasWindowsCommand
                  ? t("Run this command in an elevated Administrator PowerShell on the destination Windows Server.")
                  : t("Run this command as a sudo-capable user on the destination server.")}
              </p>

              <div className="copy-section">
                <div className="command-card">
                  <div className="command-card__header">
                    {hasWindowsCommand ? (
                      <div className="command-card__tabs" role="tablist" aria-label={t("Operating system")}>
                        <button
                          type="button"
                          role="tab"
                          aria-selected={platform === "linux"}
                          className={`command-card__tab${platform === "linux" ? " is-active" : ""}`}
                          onClick={() => setPlatform("linux")}
                        >
                          Linux
                        </button>
                        <button
                          type="button"
                          role="tab"
                          aria-selected={platform === "windows"}
                          className={`command-card__tab${platform === "windows" ? " is-active" : ""}`}
                          onClick={() => setPlatform("windows")}
                        >
                          Windows (PowerShell)
                        </button>
                      </div>
                    ) : (
                      <strong>{t("Terminal")}</strong>
                    )}
                    <CopyButton
                      value={activeCommand}
                      label={t("Copy command")}
                      className="copy-button"
                    />
                  </div>
                  <pre>
                    <code>{activeCommand}</code>
                  </pre>
                </div>
              </div>

              <div className="notice notice--warning">
                <strong>{t("Shown once.")}</strong>{" "}
                {t("This command contains a credential that expires at")}{" "}
                <LocalTime dateTime={created.ExpiresAtISO} fallback={created.ExpiresAt} />{" "}
                {t("and becomes unusable after enrollment. The master persists only its hash.")}
              </div>

              <div className="next-step">
                <span className="step-number">2</span>
                <div>
                  <h2>{t("Wait for the agent to connect")}</h2>
                  <p>
                    {t("After installation, return to Servers and refresh to see its authenticated connection state.")}
                  </p>
                </div>
              </div>

              <div className="result-card__actions">
                <Link className="button button--primary" to="/servers">
                  {t("Return to servers")}
                </Link>
                <Link className="button button--secondary" to="/servers/new">
                  {t("Add another server")}
                </Link>
              </div>
            </section>
          </>
        )}
      </AsyncState>
    </AppLayout>
  );
};
