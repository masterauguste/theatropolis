import React, { useEffect, useState } from "react";
import { Link, useNavigate } from "react-router-dom";
import type { EndUserPortalView } from "../api/types";
import { useApp } from "../context/AppContext";

interface PortalLayoutProps {
  activeNav: "overview" | "nodes";
  portal: EndUserPortalView | null | undefined;
  children: React.ReactNode;
}

export const PortalLayout: React.FC<PortalLayoutProps> = ({ activeNav, portal, children }) => {
  const navigate = useNavigate();
  const { locale, changeLocale, t, submitMutation, refreshSession } = useApp();
  const [loggingOut, setLoggingOut] = useState(false);

  useEffect(() => {
    document.body.className = "portal-page";
    return () => {
      document.body.className = "";
    };
  }, []);

  const handleLogout = async () => {
    if (loggingOut || !portal) return;
    setLoggingOut(true);
    try {
      if (portal.IsAdmin) {
        await submitMutation("/logout", {}, { formAdapter: false });
        await refreshSession();
        navigate("/login", { replace: true });
      } else {
        const res = await submitMutation(
          "/portal/logout",
          { csrf_token: portal.CSRFToken },
          { skipCSRF: true, formAdapter: false },
        );
        await refreshSession();
        navigate(res.redirect || "/login", { replace: true });
      }
    } catch {
      navigate("/login", { replace: true });
    } finally {
      setLoggingOut(false);
    }
  };

  return (
    <>
      <header className="portal-header">
        <div className="portal-header__inner">
          <div className="portal-header__left">
            <Link className="brand" to="/portal" aria-label={t("User portal")}>
              <span className="brand__mark" aria-hidden="true">
                <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round">
                  <path d="M7.5 12h3.2c2.8 0 3-5.2 6.3-5.2M10.7 12h.8c2.6 0 2.5 5.2 5.5 5.2" />
                  <circle cx="5.5" cy="12" r="2.2" fill="currentColor" stroke="none" />
                  <circle cx="18.5" cy="6.8" r="2" fill="#93c5fd" stroke="none" />
                  <circle cx="18.5" cy="17.2" r="2" fill="#5eead4" stroke="none" />
                </svg>
              </span>
              <span className="brand__text">
                <strong>Theatropolis</strong>
              </span>
            </Link>

            <nav className="portal-nav" aria-label={t("Portal navigation")}>
              <Link
                to="/portal"
                className={activeNav === "overview" ? "is-active" : undefined}
                aria-current={activeNav === "overview" ? "page" : undefined}
              >
                {t("Overview")}
              </Link>
              <Link
                to="/portal/nodes"
                className={activeNav === "nodes" ? "is-active" : undefined}
                aria-current={activeNav === "nodes" ? "page" : undefined}
              >
                {t("Nodes")}
              </Link>
            </nav>
          </div>

          <div className="portal-header__account">
            {portal?.IsAdmin && (
              <Link className="button button--secondary button--small" to="/servers">
                {t("Admin Console")}
              </Link>
            )}
            {portal?.LoginUsername && <span>{portal.LoginUsername}</span>}
            <button
              type="button"
              className="language-switch"
              onClick={() => void changeLocale(locale === "zh-CN" ? "en" : "zh-CN")}
            >
              {locale === "zh-CN" ? "English" : "中文"}
            </button>
            <button
              type="button"
              className="button button--secondary button--small"
              onClick={() => void handleLogout()}
              disabled={loggingOut}
            >
              {t("Sign out")}
            </button>
          </div>
        </div>
      </header>

      <main className="portal-main" id="main">
        {children}
      </main>
    </>
  );
};
