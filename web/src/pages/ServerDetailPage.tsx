import React, { useCallback, useEffect, useState } from "react";
import { Link, useNavigate, useParams } from "react-router-dom";
import { ApiError, fetchJSON } from "../api/client";
import type { VersionCatalogResponse } from "../api/types";
import { AppLayout } from "../components/AppLayout";
import { AsyncState } from "../components/AsyncState";
import { CopyButton } from "../components/CopyButton";
import { LocalTime } from "../components/LocalTime";
import { Modal } from "../components/Modal";
import { SelectBox } from "../components/SelectBox";
import { useApp, useDirtyForm } from "../context/AppContext";
import { usePageData } from "../hooks/usePageData";

type ServerTab = "overview" | "network" | "software" | "lifecycle";

export const ServerDetailPage: React.FC = () => {
  const { agentId = "" } = useParams();
  const navigate = useNavigate();
  const { t, locale, submitMutation, showToast } = useApp();
  const { data, loading, refreshing, error, reload } = usePageData(`/servers/${encodeURIComponent(agentId)}/manage`);

  const agent = data?.Agent;

  const [activeTab, setActiveTab] = useState<ServerTab>("overview");
  const [renameOpen, setRenameOpen] = useState(false);

  // Rename draft
  const [renameValue, setRenameValue] = useState("");
  const [renameError, setRenameError] = useState("");
  const [renameBusy, setRenameBusy] = useState(false);

  // Inline settings drafts
  const [overrideV4, setOverrideV4] = useState("");
  const [overrideV6, setOverrideV6] = useState("");
  const [domainV4, setDomainV4] = useState("");
  const [domainV6, setDomainV6] = useState("");
  const [reverseOnly, setReverseOnly] = useState("0");
  const [replaceTTL, setReplaceTTL] = useState("900");
  const [confirmRevoke, setConfirmRevoke] = useState(false);
  const [confirmForce, setConfirmForce] = useState(false);
  const [actionsError, setActionsError] = useState("");
  const [actionsBusy, setActionsBusy] = useState("");

  // Async version catalogs
  const [catalogLoaded, setCatalogLoaded] = useState(false);
  const [agentCatalogLoading, setAgentCatalogLoading] = useState(false);
  const [latestAgentVersion, setLatestAgentVersion] = useState("");
  const [agentCatalogWarning, setAgentCatalogWarning] = useState("");
  const [sbCatalogLoading, setSbCatalogLoading] = useState(false);
  const [sbOptions, setSbOptions] = useState<{ value: string; label: string }[]>([]);
  const [selectedSB, setSelectedSB] = useState("");
  const [sbCatalogWarning, setSbCatalogWarning] = useState("");

  // Sync server drafts when agent data arrives/updates
  useEffect(() => {
    if (!agent) return;
    setOverrideV4(agent.OverrideV4 || "");
    setOverrideV6(agent.OverrideV6 || "");
    setDomainV4(agent.SubscriptionDomainV4 || "");
    setDomainV6(agent.SubscriptionDomainV6 || "");
    setReverseOnly(agent.ReverseOnly ? "1" : "0");
  }, [agent?.ID, agent?.OverrideV4, agent?.OverrideV6, agent?.SubscriptionDomainV4, agent?.SubscriptionDomainV6, agent?.ReverseOnly]);

  // Reset tab & catalog state when switching servers
  useEffect(() => {
    setCatalogLoaded(false);
    setActionsError("");
    setConfirmRevoke(false);
    setConfirmForce(false);
  }, [agentId]);

  const networkDirty = Boolean(
    agent &&
      (overrideV4 !== (agent.OverrideV4 || "") ||
        overrideV6 !== (agent.OverrideV6 || "") ||
        domainV4 !== (agent.SubscriptionDomainV4 || "") ||
        domainV6 !== (agent.SubscriptionDomainV6 || "") ||
        reverseOnly !== (agent.ReverseOnly ? "1" : "0")),
  );
  useDirtyForm("server-rename", renameOpen && renameValue !== (agent?.Name || ""));
  useDirtyForm("server-network", networkDirty && !actionsBusy);

  // Poll pending deployment or software update status
  useEffect(() => {
    const updatingSoftware =
      agent?.Update?.StatusClass === "pending" || agent?.SingBoxUpdate?.StatusClass === "pending";
    if (!agent?.Deployment?.Pending && !updatingSoftware) return;
    const timer = window.setInterval(async () => {
      if (document.hidden) return;
      try {
        if (updatingSoftware) {
          void reload();
          return;
        }
        if (agent?.DeploymentStatusURL) {
          const res = await fetchJSON<{ pending?: boolean }>(agent.DeploymentStatusURL);
          if (!res.pending) {
            void reload();
          }
        }
      } catch {
        // ignore transient polling failure
      }
    }, 3000);
    return () => window.clearInterval(timer);
  }, [
    agent?.Deployment?.Pending,
    agent?.DeploymentStatusURL,
    agent?.Update?.StatusClass,
    agent?.SingBoxUpdate?.StatusClass,
    reload,
  ]);

  const loadCatalogs = useCallback(async () => {
    if (!agent) return;
    setAgentCatalogLoading(true);
    setSbCatalogLoading(true);
    setAgentCatalogWarning("");
    setSbCatalogWarning("");
    setCatalogLoaded(true);
    const base = `/servers/${encodeURIComponent(agent.ID)}/versions`;

    const fetchAgent = fetchJSON<VersionCatalogResponse>(`${base}?catalog=agent`)
      .then((a) => {
        setLatestAgentVersion(a.latest_version || "");
        if (a.agent_catalog_warning) setAgentCatalogWarning(a.agent_catalog_warning);
      })
      .catch((err) => {
        setAgentCatalogWarning(err instanceof Error ? err.message : t("unavailable"));
      })
      .finally(() => {
        setAgentCatalogLoading(false);
      });

    const fetchSingBox = fetchJSON<VersionCatalogResponse>(`${base}?catalog=sing-box`)
      .then((sb) => {
        const list = (sb.sing_box_versions || []).map((v) => ({
          value: v.Tag,
          label: `${v.Tag} (${v.Branch})`,
        }));
        setSbOptions(list);
        setSelectedSB(sb.latest_sing_box_version || list[0]?.value || "");
        if (sb.sing_box_catalog_warning) setSbCatalogWarning(sb.sing_box_catalog_warning);
      })
      .catch((err) => {
        setSbCatalogWarning(err instanceof Error ? err.message : t("unavailable"));
        setSbOptions([]);
        setSelectedSB("");
      })
      .finally(() => {
        setSbCatalogLoading(false);
      });

    await Promise.all([fetchAgent, fetchSingBox]);
  }, [agent, t]);

  useEffect(() => {
    if (activeTab === "software" && agent && !catalogLoaded) {
      void loadCatalogs();
    }
  }, [activeTab, agent, catalogLoaded, loadCatalogs]);

  const openRename = () => {
    if (!agent) return;
    setRenameValue(agent.Name);
    setRenameError("");
    setRenameOpen(true);
  };

  const handleRename = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!agent || renameBusy) return;
    setRenameBusy(true);
    setRenameError("");
    try {
      await submitMutation(`/servers/${encodeURIComponent(agent.ID)}/rename`, {
        display_name: renameValue.trim(),
      });
      setRenameOpen(false);
      showToast(t("Server renamed."));
      await reload();
    } catch (err) {
      setRenameError(err instanceof ApiError ? err.message : t("Could not rename server."));
    } finally {
      setRenameBusy(false);
    }
  };

  const runServerAction = async (
    key: string,
    url: string,
    fields: Record<string, string>,
    options?: { followRedirect?: boolean; successMessage?: string },
  ) => {
    if (actionsBusy) return;
    setActionsBusy(key);
    setActionsError("");
    try {
      const res = await submitMutation(url, fields);
      if (options?.followRedirect && res.redirect) {
        if (options.successMessage || res.notice) {
          showToast(res.notice || options.successMessage || "");
        }
        navigate(res.redirect);
        return;
      }
      showToast(res.notice || options?.successMessage || t("Saved."));
      await reload();
    } catch (err) {
      setActionsError(err instanceof ApiError ? err.message : t("Request failed."));
    } finally {
      setActionsBusy("");
    }
  };

  const formatRunning = (version: string | undefined, fallbackKey: string) => {
    const label = version || t(fallbackKey);
    return locale === "zh-CN" ? `当前运行 ${label}` : `Running ${label}`;
  };

  return (
    <AppLayout activeNav="servers" width="wide">
      <AsyncState loading={loading} error={error} onRetry={() => void reload()}>
        {agent && (
          <>
            <nav className="breadcrumbs" aria-label={t("Breadcrumb")}>
              <Link to="/servers">{t("Servers")}</Link>
              <span aria-hidden="true">/</span>
              <span aria-current="page">{agent.Name}</span>
            </nav>

            <header className="page-header">
              <div>
                <p className="eyebrow">{t("Server management")}</p>
                <div className="proxy-node-page-header__title">
                  <h1>{agent.Name}</h1>
                  <button
                    type="button"
                    className="button button--secondary button--icon-only"
                    aria-label={t("Rename Server")}
                    onClick={openRename}
                  >
                    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                      <path d="M4 20h4l11-11a2.8 2.8 0 0 0-4-4L4 16v4Z" />
                      <path d="m13.5 6.5 4 4" />
                    </svg>
                  </button>
                </div>
              </div>
              <div className="page-header__actions">
                <button
                  type="button"
                  className="button button--secondary button--icon"
                  aria-label={t("Refresh server status")}
                  disabled={refreshing}
                  onClick={() => void reload()}
                >
                  <svg viewBox="0 0 24 24" aria-hidden="true">
                    <path d="M20 11a8 8 0 1 0-2.3 5.7M20 5v6h-6" />
                  </svg>
                  {t("Refresh")}
                </button>
              </div>
            </header>

            <section className="server-summary" aria-label={t("Server")}>
              <article className="summary-card">
                <span className="summary-card__label">{t("Enrollment")}</span>
                <span className={`status status--${agent.EnrollmentClass}`}>
                  <span aria-hidden="true" />
                  {agent.EnrollmentLabel}
                </span>
              </article>
              <article className="summary-card">
                <span className="summary-card__label">{t("Control connection")}</span>
                <span className={`status status--${agent.ConnectionClass}`}>
                  <span aria-hidden="true" />
                  {agent.ConnectionLabel}
                </span>
                {agent.ConnectionDetail && <small>{agent.ConnectionDetail}</small>}
              </article>
              <article className="summary-card">
                <span className="summary-card__label">{t("Proxy Node readiness")}</span>
                {agent.ConfigurationEnabled ? (
                  <strong className="summary-card__value summary-card__value--positive">{t("Ready")}</strong>
                ) : (
                  <>
                    <strong className="summary-card__value">
                      {agent.Online ? t("Upgrade required") : t("Unavailable")}
                    </strong>
                    {agent.ConfigurationHint && <small>{agent.ConfigurationHint}</small>}
                  </>
                )}
              </article>
              <article className="summary-card">
                <span className="summary-card__label">{t("Agent version")}</span>
                {agent.Update?.StatusClass === "pending" ? (
                  <>
                    <span className="status status--pending">
                      <span aria-hidden="true" />
                      {t("Updating")}
                    </span>
                    <small>{agent.Update.TargetVersion ? `→ ${agent.Update.TargetVersion}` : agent.AgentVersion}</small>
                  </>
                ) : agent.AgentVersion ? (
                  <>
                    <strong className="summary-card__value">{agent.AgentVersion}</strong>
                    <small>
                      {agent.OperatingSystem} / {agent.Architecture}
                    </small>
                  </>
                ) : (
                  <strong className="summary-card__value">{t("Unknown")}</strong>
                )}
              </article>
              <article className="summary-card">
                <span className="summary-card__label">{t("sing-box version")}</span>
                {agent.SingBoxUpdate?.StatusClass === "pending" ? (
                  <>
                    <span className="status status--pending">
                      <span aria-hidden="true" />
                      {t("Updating")}
                    </span>
                    <small>
                      {agent.SingBoxUpdate.TargetVersion ? `→ ${agent.SingBoxUpdate.TargetVersion}` : agent.SingBoxVersion}
                    </small>
                  </>
                ) : (
                  <>
                    <strong className="summary-card__value">{agent.SingBoxVersion || t("Unknown")}</strong>
                    <small>{agent.ReverseOnly ? t("CGNAT / Reverse-only") : t("Publicly reachable")}</small>
                  </>
                )}
              </article>
              {agent.ACMEHTTP01Relay && (
                <article className="summary-card">
                  <span className="summary-card__label">{t("ACME HTTP-01")}</span>
                  <strong className="summary-card__value summary-card__value--positive">{t("Local relay ready")}</strong>
                  <small>{t("Caddy owns public port 80 and relays Agent challenges internally.")}</small>
                </article>
              )}
            </section>

            <div className="page-tabs" role="tablist" aria-label={t("Server sections")}>
              <button
                type="button"
                role="tab"
                aria-selected={activeTab === "overview"}
                className={`page-tabs__item ${activeTab === "overview" ? "is-active" : ""}`}
                onClick={() => {
                  setActionsError("");
                  setActiveTab("overview");
                }}
              >
                {t("Overview")}
              </button>
              <button
                type="button"
                role="tab"
                aria-selected={activeTab === "network"}
                className={`page-tabs__item ${activeTab === "network" ? "is-active" : ""}`}
                onClick={() => {
                  setActionsError("");
                  setActiveTab("network");
                }}
              >
                {t("Network & Domains")}
              </button>
              <button
                type="button"
                role="tab"
                aria-selected={activeTab === "software"}
                className={`page-tabs__item ${activeTab === "software" ? "is-active" : ""}`}
                onClick={() => {
                  setActionsError("");
                  setActiveTab("software");
                }}
              >
                {t("Software & Updates")}
              </button>
              <button
                type="button"
                role="tab"
                aria-selected={activeTab === "lifecycle"}
                className={`page-tabs__item ${activeTab === "lifecycle" ? "is-active" : ""}`}
                onClick={() => {
                  setActionsError("");
                  setActiveTab("lifecycle");
                }}
              >
                {t("Replace & Remove")}
              </button>
            </div>

            {actionsError && (
              <div className="notice notice--error" role="alert">
                {actionsError}
              </div>
            )}

            {activeTab === "overview" && (
              <div className="stack">
                <section className="panel entrance-usage">
                  <div className="panel__header">
                    <h2>{t("Entrance Traffic")}</h2>
                  </div>
                  <dl className="server-usage-grid">
                    <div>
                      <dt>{t("Finite Quota Allocated")}</dt>
                      <dd>{agent.EntranceAllocated}</dd>
                    </div>
                    <div>
                      <dt>{t("Finite Quota Used")}</dt>
                      <dd>{agent.EntranceUsed}</dd>
                    </div>
                    <div>
                      <dt>{t("Unlimited Users")}</dt>
                      <dd>{agent.EntranceUnlimited}</dd>
                    </div>
                  </dl>
                </section>

                <section className="panel">
                  <div className="panel__header">
                    <h2>{t("Proxy Node Assignments")}</h2>
                    <Link className="button button--primary" to="/proxy-nodes">
                      {t("Open Proxy Nodes")}
                    </Link>
                  </div>
                  {agent.ProxyNodeReferences && agent.ProxyNodeReferences.length > 0 ? (
                    <div className="membership-list">
                      {agent.ProxyNodeReferences.map((ref) => (
                        <Link key={ref.ID} to={ref.URL}>
                          <span>
                            <strong>{ref.Name}</strong>
                            <small>
                              {ref.Desired && (
                                <>
                                  {t("Configured")}: {ref.DesiredEntrance ? t("Entrance") : ""}
                                  {ref.DesiredEntrance && ref.DesiredRelayHops ? " · " : ""}
                                  {ref.DesiredRelayHops ? ref.DesiredRelayHopLabel : ""}
                                </>
                              )}
                              {ref.Desired && ref.Applied ? " · " : ""}
                              {ref.Applied && (
                                <>
                                  {t("Applied")}: {ref.AppliedEntrance ? t("Entrance") : ""}
                                  {ref.AppliedEntrance && ref.AppliedRelayHops ? " · " : ""}
                                  {ref.AppliedRelayHops ? ref.AppliedRelayHopLabel : ""}
                                </>
                              )}
                            </small>
                          </span>
                          {ref.Applied && !ref.Desired ? (
                            <span className="membership-status membership-status--pending">{t("Pending Retirement")}</span>
                          ) : ref.Desired && !ref.Applied ? (
                            <span className="membership-status membership-status--pending">{t("Pending Apply")}</span>
                          ) : (
                            <span aria-hidden="true">→</span>
                          )}
                        </Link>
                      ))}
                    </div>
                  ) : agent.RetirementPending ? (
                    <div className="panel__empty">
                      <strong>{t("Topology Retirement Pending")}</strong>
                      <p>{t("This Server still owns an applied managed configuration. Finish or retry the Proxy Node change before removing it.")}</p>
                    </div>
                  ) : (
                    <div className="panel__empty">
                      <p>{t("This Server is not used by any Proxy Node.")}</p>
                    </div>
                  )}
                </section>

                <section className="panel">
                  <div className="panel__header">
                    <h2>{t("Latest deployment")}</h2>
                    {agent.Deployment && (
                      <span className={`status status--${agent.Deployment.StatusClass}`}>
                        <span aria-hidden="true" />
                        {agent.Deployment.StatusLabel}
                      </span>
                    )}
                  </div>
                  {agent.Deployment ? (
                    <>
                      <dl className="detail-list">
                        <div>
                          <dt>{t("Revision")}</dt>
                          <dd>
                            <code>{agent.Deployment.RevisionID}</code>
                          </dd>
                        </div>
                        <div>
                          <dt>SHA-256</dt>
                          <dd>
                            <code>{agent.Deployment.Digest}</code>
                          </dd>
                        </div>
                        <div>
                          <dt>{t("Updated")}</dt>
                          <dd>
                            <LocalTime dateTime={agent.Deployment.UpdatedAt} />
                          </dd>
                        </div>
                      </dl>
                      {agent.Deployment.Diagnostic && (
                        <div className="diagnostic">
                          <strong>{t("Agent diagnostic")}</strong>
                          <pre>{agent.Deployment.Diagnostic}</pre>
                        </div>
                      )}
                    </>
                  ) : (
                    <div className="panel__empty">
                      <p>{t("No configuration has been sent to this agent yet.")}</p>
                    </div>
                  )}
                </section>
              </div>
            )}

            {activeTab === "network" && (() => {
              const interfaceV4 = agent.InterfaceV4 || [];
              const interfaceV6 = agent.InterfaceV6 || [];
              const detectedRows: { family: "IPv4" | "IPv6"; ip: string }[] = [];
              if (interfaceV4.length > 0) {
                for (const ip of interfaceV4) detectedRows.push({ family: "IPv4", ip });
              } else if (agent.IPv4) {
                detectedRows.push({ family: "IPv4", ip: agent.IPv4 });
              }
              if (interfaceV6.length > 0) {
                for (const ip of interfaceV6) detectedRows.push({ family: "IPv6", ip });
              } else if (agent.IPv6) {
                detectedRows.push({ family: "IPv6", ip: agent.IPv6 });
              }
              return (
              <div className="split-panels">
                <section className="panel stack">
                  <div className="panel__header">
                    <div>
                      <h2>{t("Server addresses")}</h2>
                      <p className="muted">
                        {t("Detected public IP addresses on this server's network interfaces.")}
                      </p>
                    </div>
                  </div>
                  <div className="server-ip-cards">
                    {detectedRows.length > 0 ? (
                      detectedRows.map((row) => {
                        const localBind = agent.InterfaceBindings?.[row.ip];
                        return (
                          <div key={`${row.family}-${row.ip}`} className="server-ip-row">
                            <span className="protocol-badge">{row.family}</span>
                            <code>{row.ip}</code>
                            {localBind && <small className="muted">→ {localBind}</small>}
                            <CopyButton value={row.ip} />
                          </div>
                        );
                      })
                    ) : (
                      <div className="server-ip-row">
                        <span className="muted">{t("No public IP addresses detected yet.")}</span>
                      </div>
                    )}
                  </div>

                  <form
                    className="stack stack--compact"
                    onSubmit={(e) => {
                      e.preventDefault();
                      void runServerAction(
                        "address-overrides",
                        `/servers/${encodeURIComponent(agent.ID)}/address`,
                        { override_ipv4: overrideV4.trim(), override_ipv6: overrideV6.trim() },
                        { successMessage: t("Address overrides saved.") },
                      );
                    }}
                    noValidate
                  >
                    <h3>{t("Address overrides")}</h3>
                    <div className="builder-fields">
                      <label className="field">
                        <span>
                          {t("IPv4 override")} <span className="field__optional">{t("Optional")}</span>
                        </span>
                        <input
                          value={overrideV4}
                          onChange={(e) => setOverrideV4(e.target.value)}
                          placeholder={t("Automatic")}
                          autoComplete="off"
                          spellCheck={false}
                          maxLength={64}
                        />
                      </label>
                      <label className="field">
                        <span>
                          {t("IPv6 override")} <span className="field__optional">{t("Optional")}</span>
                        </span>
                        <input
                          value={overrideV6}
                          onChange={(e) => setOverrideV6(e.target.value)}
                          placeholder={t("Automatic")}
                          autoComplete="off"
                          spellCheck={false}
                          maxLength={64}
                        />
                      </label>
                    </div>
                    <button type="submit" className="button button--secondary" disabled={Boolean(actionsBusy)}>
                      {actionsBusy === "address-overrides" ? t("Saving…") : t("Save address overrides")}
                    </button>
                  </form>
                </section>

                <div className="stack">
                  <section className="panel stack">
                    <div className="panel__header">
                      <div>
                        <h2>{t("Subscription addresses")}</h2>
                        <p className="muted">
                          {agent.SubscriptionDomainV4 || agent.SubscriptionDomainV6
                            ? t("Custom domains")
                            : t("Automatic IP addresses")}
                        </p>
                      </div>
                    </div>
                    <form
                      className="stack stack--compact"
                      onSubmit={(e) => {
                        e.preventDefault();
                        void runServerAction(
                          "domains",
                          `/servers/${encodeURIComponent(agent.ID)}/subscription-domains`,
                          { subscription_domain_ipv4: domainV4, subscription_domain_ipv6: domainV6 },
                          { successMessage: t("Subscription domains saved.") },
                        );
                      }}
                      noValidate
                    >
                      <label className="field">
                        <span>
                          {t("IPv4 domain")} <span className="field__optional">{t("Optional")}</span>
                        </span>
                        <input
                          value={domainV4}
                          onChange={(e) => setDomainV4(e.target.value)}
                          placeholder="ipv4.proxy.example.com"
                          autoComplete="off"
                          spellCheck={false}
                          maxLength={253}
                        />
                      </label>
                      <label className="field">
                        <span>
                          {t("IPv6 domain")} <span className="field__optional">{t("Optional")}</span>
                        </span>
                        <input
                          value={domainV6}
                          onChange={(e) => setDomainV6(e.target.value)}
                          placeholder="ipv6.proxy.example.com"
                          autoComplete="off"
                          spellCheck={false}
                          maxLength={253}
                        />
                      </label>
                      <button type="submit" className="button button--secondary" disabled={Boolean(actionsBusy)}>
                        {actionsBusy === "domains" ? t("Saving…") : t("Save server settings")}
                      </button>
                    </form>
                  </section>

                  <section className="panel stack">
                    <div className="panel__header">
                      <h2>{t("Connectivity mode")}</h2>
                    </div>
                    <form
                      className="stack stack--compact"
                      onSubmit={(e) => {
                        e.preventDefault();
                        void runServerAction(
                          "connectivity",
                          `/servers/${encodeURIComponent(agent.ID)}/connectivity`,
                          { reverse_only: reverseOnly },
                          { successMessage: t("Connectivity mode saved.") },
                        );
                      }}
                      noValidate
                    >
                      <label className="field">
                        <span>{t("Connectivity mode")}</span>
                        <SelectBox
                          searchable={false}
                          value={reverseOnly}
                          onChange={setReverseOnly}
                          options={[
                            { value: "0", label: t("Publicly reachable") },
                            { value: "1", label: t("CGNAT / Reverse-only") },
                          ]}
                        />
                        <small>{t("Retire existing desired and applied Hops before changing connectivity mode.")}</small>
                      </label>
                      <button type="submit" className="button button--secondary" disabled={Boolean(actionsBusy)}>
                        {actionsBusy === "connectivity" ? t("Saving…") : t("Save Connectivity")}
                      </button>
                    </form>
                  </section>
                </div>
              </div>
              );
            })()}

            {activeTab === "software" && (
              <div className="stack">
                <div className="server-software-toolbar">
                  <button
                    type="button"
                    className="button button--secondary button--small"
                    disabled={agentCatalogLoading || sbCatalogLoading}
                    onClick={() => void loadCatalogs()}
                  >
                    {agentCatalogLoading || sbCatalogLoading ? t("Checking…") : t("Check again")}
                  </button>
                </div>

                <div className="split-panels">
                  <section className="panel stack">
                    <div className="panel__header">
                      <div>
                        <h2>{t("sing-box runtime")}</h2>
                        <p className="muted">{formatRunning(agent.SingBoxVersion, "not detected")}</p>
                      </div>
                    </div>

                    {agent.SingBoxUpdate && (
                      <dl className="detail-list detail-list--compact">
                        <div>
                          <dt>{t("Update status")}</dt>
                          <dd>
                            <span className={`status status--${agent.SingBoxUpdate.StatusClass}`}>
                              <span aria-hidden="true" />
                              {agent.SingBoxUpdate.StatusLabel}
                            </span>
                          </dd>
                        </div>
                        <div>
                          <dt>{t("Target")}</dt>
                          <dd>
                            <code>{agent.SingBoxUpdate.TargetVersion}</code>
                          </dd>
                        </div>
                        <div>
                          <dt>{t("Reported running")}</dt>
                          <dd>
                            <code>{agent.SingBoxUpdate.RunningVersion}</code>
                          </dd>
                        </div>
                        <div>
                          <dt>{t("Updated")}</dt>
                          <dd>
                            <LocalTime dateTime={agent.SingBoxUpdate.UpdatedAt} />
                          </dd>
                        </div>
                      </dl>
                    )}
                    {agent.SingBoxUpdate?.Diagnostic && (
                      <div className="diagnostic">
                        <strong>{t("sing-box update diagnostic")}</strong>
                        <pre>{agent.SingBoxUpdate.Diagnostic}</pre>
                      </div>
                    )}
                    <form
                      className="stack stack--compact"
                      onSubmit={(e) => {
                        e.preventDefault();
                        void runServerAction(
                          "sing-box",
                          `/servers/${encodeURIComponent(agent.ID)}/sing-box-update`,
                          { target_version: selectedSB },
                          { successMessage: t("sing-box update scheduled.") },
                        );
                      }}
                      noValidate
                    >
                      <label className="field">
                        <span>{t("sing-box release")}</span>
                        <SelectBox
                          value={selectedSB}
                          onChange={setSelectedSB}
                          disabled={!agent.SingBoxUpdateEnabled || sbCatalogLoading || sbOptions.length === 0}
                          placeholder={sbCatalogLoading ? t("loading available versions…") : t("No versions available")}
                          options={sbOptions}
                        />
                        {sbCatalogLoading && (
                          <small className="inline-loading">
                            <span className="loading-spinner loading-spinner--small" aria-hidden="true" />
                            <span>{t("Loading releases…")}</span>
                          </small>
                        )}
                        {agent.SingBoxUpdateHint && <small>{agent.SingBoxUpdateHint}</small>}
                        {sbCatalogWarning && <small className="field-warning">{sbCatalogWarning}</small>}
                      </label>
                      <button
                        type="submit"
                        className="button button--primary"
                        disabled={!agent.SingBoxUpdateEnabled || Boolean(actionsBusy) || !selectedSB}
                      >
                        {actionsBusy === "sing-box" ? t("Scheduling…") : t("Install selected sing-box version")}
                      </button>
                    </form>
                  </section>

                  <section className="panel stack">
                    <div className="panel__header">
                      <div>
                        <h2>{t("Agent software")}</h2>
                        <p className="muted">{formatRunning(agent.AgentVersion, "unknown version")}</p>
                      </div>
                    </div>

                    {agent.Update && (
                      <dl className="detail-list detail-list--compact">
                        <div>
                          <dt>{t("Update status")}</dt>
                          <dd>
                            <span className={`status status--${agent.Update.StatusClass}`}>
                              <span aria-hidden="true" />
                              {agent.Update.StatusLabel}
                            </span>
                          </dd>
                        </div>
                        <div>
                          <dt>{t("Target")}</dt>
                          <dd>
                            <code>{agent.Update.TargetVersion}</code>
                          </dd>
                        </div>
                        <div>
                          <dt>{t("Reported running")}</dt>
                          <dd>
                            <code>{agent.Update.RunningVersion}</code>
                          </dd>
                        </div>
                        <div>
                          <dt>{t("Updated")}</dt>
                          <dd>
                            <LocalTime dateTime={agent.Update.UpdatedAt} />
                          </dd>
                        </div>
                      </dl>
                    )}
                    {agent.Update?.Diagnostic && (
                      <div className="diagnostic">
                        <strong>{t("Update diagnostic")}</strong>
                        <pre>{agent.Update.Diagnostic}</pre>
                      </div>
                    )}
                    <dl className="detail-list detail-list--compact">
                      <div>
                        <dt>{t("Current version")}</dt>
                        <dd>
                          <code>{agent.AgentVersion || t("Unknown")}</code>
                        </dd>
                      </div>
                      <div>
                        <dt>{t("Latest available")}</dt>
                        <dd className="inline-loading">
                          {agentCatalogLoading && <span className="loading-spinner loading-spinner--small" aria-hidden="true" />}
                          <code>{agentCatalogLoading ? t("loading…") : latestAgentVersion || t("unavailable")}</code>
                        </dd>
                      </div>
                    </dl>
                    {agent.UpdateHint && <small>{agent.UpdateHint}</small>}
                    {agentCatalogWarning && <small className="field-warning">{agentCatalogWarning}</small>}
                    <button
                      type="button"
                      className="button button--primary"
                      disabled={!agent.UpdateEnabled || Boolean(actionsBusy) || !latestAgentVersion}
                      onClick={() =>
                        void runServerAction(
                          "agent-update",
                          `/servers/${encodeURIComponent(agent.ID)}/agent-update`,
                          { target_version: latestAgentVersion },
                          { successMessage: t("Agent update requested.") },
                        )
                      }
                    >
                      {actionsBusy === "agent-update" ? t("Requesting…") : t("Update agent to latest")}
                    </button>
                  </section>
                </div>
              </div>
            )}

            {activeTab === "lifecycle" && (
              <div className="split-panels">
                {agent.CanReplace && (
                  <section className="panel stack">
                    <div className="panel__header">
                      <div>
                        <h2>{t("Replace Agent")}</h2>
                        <p className="muted">{t("Move this identity and its profile to another server")}</p>
                      </div>
                    </div>
                    <p>
                      {t("The current Agent remains authorized until the replacement uses its one-time token. At that moment the old connection is closed and this master immediately deploys the retained profile to the replacement.")}
                    </p>
                    <form
                      className="stack"
                      onSubmit={(e) => {
                        e.preventDefault();
                        void runServerAction(
                          "replace",
                          `/servers/${encodeURIComponent(agent.ID)}/replace`,
                          { agent_id: agent.ID, ttl_seconds: replaceTTL },
                          { followRedirect: true },
                        );
                      }}
                      noValidate
                    >
                      <label className="field">
                        <span>{t("Command lifetime")}</span>
                        <SelectBox
                          searchable={false}
                          value={replaceTTL}
                          onChange={setReplaceTTL}
                          options={[
                            { value: "900", label: t("15 minutes · Recommended") },
                            { value: "3600", label: t("1 hour") },
                            { value: "86400", label: t("24 hours") },
                          ]}
                        />
                      </label>
                      <button type="submit" className="button button--secondary" disabled={Boolean(actionsBusy)}>
                        {t("Create replacement command")}
                      </button>
                    </form>
                  </section>
                )}

                <section className="panel panel--danger stack">
                  <div className="panel__header">
                    <div>
                      <h2>{t("Revoke access")}</h2>
                      <p className="muted">
                        {agent.RemovalBlocked
                          ? t("Move Proxy Node Hops First")
                          : t("Disconnect and invalidate this identity")}
                      </p>
                    </div>
                  </div>
                  {agent.RemovalBlocked ? (
                    <>
                      {agent.ProxyNodeReferences && agent.ProxyNodeReferences.length > 0 ? (
                        <>
                          <p>
                            {t("This Server cannot be removed while Proxy Nodes use it. Move the affected Hops to another Server, or delete the branches or Proxy Nodes that use them first.")}
                          </p>
                          <div className="membership-list">
                            {agent.ProxyNodeReferences.map((ref) => (
                              <Link key={ref.ID} to={ref.URL}>
                                <span>
                                  <strong>{ref.Name}</strong>
                                  <small>
                                    {ref.Desired ? t("Configured") : ""}
                                    {ref.Desired && ref.Applied ? " · " : ""}
                                    {ref.Applied ? t("Applied") : ""}
                                  </small>
                                </span>
                                <span aria-hidden="true">→</span>
                              </Link>
                            ))}
                          </div>
                        </>
                      ) : (
                        <p>
                          {t("This Server still owns an applied managed configuration. Finish or retry the Proxy Node change before removing it.")}
                        </p>
                      )}
                      <Link className="button button--secondary" to="/proxy-nodes">
                        {t("Review Proxy Nodes")}
                      </Link>
                      {agent.CanForceRemove && (
                        <form
                          className="stack"
                          onSubmit={(e) => {
                            e.preventDefault();
                            if (!confirmForce) return;
                            void runServerAction(
                              "force-revoke",
                              `/servers/${encodeURIComponent(agent.ID)}/revoke`,
                              { agent_id: agent.ID, force: "yes", confirm_revoke: "yes" },
                              { followRedirect: true },
                            );
                          }}
                          noValidate
                        >
                          <p>
                            {t("Only when this machine is permanently gone: forget this Server without delivering a retirement profile. Remaining Proxy Node references turn into deleted-Server entries that you redirect or delete afterwards, and pending changes that wait for this Server finish locally. If the machine ever comes back, its Agent stays locked out and must be reinstalled.")}
                          </p>
                          <label className="danger-confirm">
                            <input
                              type="checkbox"
                              checked={confirmForce}
                              onChange={(e) => setConfirmForce(e.target.checked)}
                              required
                            />
                            <span>
                              {t("I understand the machine is permanently gone and its last configuration cannot be withdrawn remotely.")}
                            </span>
                          </label>
                          <button
                            type="submit"
                            className="button button--danger"
                            disabled={!confirmForce || Boolean(actionsBusy)}
                          >
                            {t("Force remove offline Server")}
                          </button>
                        </form>
                      )}
                    </>
                  ) : (
                    <form
                      className="stack"
                      onSubmit={(e) => {
                        e.preventDefault();
                        if (!confirmRevoke) return;
                        void runServerAction(
                          "revoke",
                          `/servers/${encodeURIComponent(agent.ID)}/revoke`,
                          { agent_id: agent.ID, confirm_revoke: "yes" },
                          { followRedirect: true },
                        );
                      }}
                      noValidate
                    >
                      <p>
                        {t("This immediately closes an active control session and invalidates enrollment credentials. It does not uninstall the remote agent or stop its current sing-box process.")}
                      </p>
                      <label className="danger-confirm">
                        <input
                          type="checkbox"
                          checked={confirmRevoke}
                          onChange={(e) => setConfirmRevoke(e.target.checked)}
                          required
                        />
                        <span>{t("I understand that this agent will need a new enrollment credential to reconnect.")}</span>
                      </label>
                      <button
                        type="submit"
                        className="button button--danger"
                        disabled={!confirmRevoke || Boolean(actionsBusy)}
                      >
                        {agent.RevokeLabel}
                      </button>
                    </form>
                  )}
                </section>
              </div>
            )}

            <Modal
              open={renameOpen}
              onClose={() => setRenameOpen(false)}
              eyebrow={t("Server")}
              title={t("Rename Server")}
              className="resource-modal"
            >
              <form onSubmit={(e) => void handleRename(e)} noValidate>
                <div className="modal__body stack">
                  {renameError && (
                    <div className="notice notice--error" role="alert">
                      {renameError}
                    </div>
                  )}
                  <label className="field">
                    <span>{t("Server Name")}</span>
                    <input
                      value={renameValue}
                      onChange={(e) => setRenameValue(e.target.value)}
                      required
                      autoFocus
                    />
                  </label>
                  <dl className="detail-list detail-list--compact">
                    <div>
                      <dt>{t("Server Record ID")}</dt>
                      <dd>
                        <code>{agent.ID}</code>
                      </dd>
                    </div>
                  </dl>
                </div>
                <footer className="modal__footer">
                  <button type="button" className="button button--secondary" onClick={() => setRenameOpen(false)}>
                    {t("Cancel")}
                  </button>
                  <button type="submit" className="button button--primary" disabled={renameBusy}>
                    {renameBusy ? t("Saving…") : t("Save Name")}
                  </button>
                </footer>
              </form>
            </Modal>
          </>
        )}
      </AsyncState>
    </AppLayout>
  );
};
