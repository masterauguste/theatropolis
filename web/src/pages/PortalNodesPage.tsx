import React, { useMemo, useState } from "react";
import { Link } from "react-router-dom";
import { AsyncState } from "../components/AsyncState";
import { CopyButton } from "../components/CopyButton";
import { LocalTime } from "../components/LocalTime";
import { PortalLayout } from "../components/PortalLayout";
import { useApp } from "../context/AppContext";
import { usePageData } from "../hooks/usePageData";

export const PortalNodesPage: React.FC = () => {
  const { t, countLabel } = useApp();
  const { data, loading, error, reload } = usePageData("/portal/nodes");
  const [query, setQuery] = useState("");
  const portal = data?.EndUserPortal;

  const nodes = useMemo(() => portal?.Nodes || [], [portal]);
  const filteredNodes = useMemo(() => {
    const q = query.trim().toLocaleLowerCase();
    if (!q) return nodes;
    return nodes.filter((node) =>
      [node.Name, node.PlanName, node.Protocol, node.EntranceAgent, ...(node.Addresses || []), node.ServerName]
        .filter((value): value is string => Boolean(value))
        .some((value) => value.toLocaleLowerCase().includes(q)),
    );
  }, [nodes, query]);

  return (
    <PortalLayout activeNav="nodes" portal={portal}>
      <header className="page-header">
        <div>
          <p className="eyebrow">{t("User portal")}</p>
          <h1>{t("Nodes")}</h1>
        </div>
        {nodes.length > 0 && (
          <div className="page-header__actions">
            <span className="panel__count">{countLabel(nodes.length, "node")}</span>
          </div>
        )}
      </header>

      <AsyncState loading={loading} error={error} onRetry={() => void reload()}>
        {portal && (
          <>
            {portal.AdminAccessDisabled ? (
              <section className="panel">
                <div className="panel__empty panel__empty--action">
                  <strong>{t("Administrator Proxy Access is disabled.")}</strong>
                  <p className="form-help">
                    {t("Enable Administrator Proxy Access in Settings to view your personal subscriptions and nodes here.")}
                  </p>
                  <Link className="button button--primary" to="/settings">
                    {t("Open Settings")}
                  </Link>
                </div>
              </section>
            ) : nodes.length === 0 ? (
              <section className="panel">
                <div className="panel__empty">
                  <strong>{t("No Proxy Nodes are assigned to this account yet.")}</strong>
                </div>
              </section>
            ) : (
              <>
                {nodes.length > 1 && (
                  <div className="portal-nodes-toolbar">
                    <input
                      type="search"
                      value={query}
                      onChange={(e) => setQuery(e.target.value)}
                      placeholder={t("Search nodes by name, protocol, or address")}
                      aria-label={t("Search nodes by name, protocol, or address")}
                    />
                  </div>
                )}

                {filteredNodes.length === 0 ? (
                  <section className="panel">
                    <div className="panel__empty">
                      <strong>{t("No nodes match your filter.")}</strong>
                    </div>
                  </section>
                ) : (
                  <div className="portal-node-detail-list">
                    {filteredNodes.map((node) => (
                      <section
                        key={`${node.PlanSubscriptionID || "direct"}-${node.ID || node.Name}`}
                        className="panel portal-node-detail-card"
                      >
                        <header className="portal-node-detail-card__header">
                          <span className={`node-role-chip__mark node-role-chip__mark--${node.Tone}`} aria-hidden="true">
                            {node.Initial}
                          </span>
                          <div className="portal-node-detail-card__title">
                            <h2>
                              {node.Name}
                              {node.MultiplierLabel && (
                                <>
                                  {" "}
                                  <span className="multiplier-badge">{node.MultiplierLabel}</span>
                                </>
                              )}
                            </h2>
                            {node.PendingApply ? (
                              <small>{t("Entrance is not available until topology is applied.")}</small>
                            ) : (
                              <small>
                                {node.PlanName ? `${node.PlanName} · ` : ""}
                                {node.Protocol}
                                {node.EntranceAgent ? ` · ${node.EntranceAgent}` : ""}
                              </small>
                            )}
                          </div>
                          <span className={`membership-status membership-status--${node.StatusClass}`}>
                            {node.StatusLabel}
                          </span>
                        </header>

                        <div className="portal-node-detail-card__body">
                          {!node.PendingApply && (
                            <dl className="portal-node-connection-facts">
                              <div>
                                <dt>{t("Protocol")}</dt>
                                <dd>{node.Protocol || "—"}</dd>
                              </div>
                              <div>
                                <dt>{t("Port")}</dt>
                                <dd>{node.ListenPort ? String(node.ListenPort) : "—"}</dd>
                              </div>
                              <div>
                                <dt>{t("Address")}</dt>
                                <dd>
                                  {node.Addresses && node.Addresses.length > 0 ? node.Addresses.join(", ") : "—"}
                                </dd>
                              </div>
                              {node.ServerName && (
                                <div>
                                  <dt>SNI</dt>
                                  <dd>{node.ServerName}</dd>
                                </div>
                              )}
                              {node.TLSMode && (
                                <div>
                                  <dt>TLS</dt>
                                  <dd>{node.TLSMode}</dd>
                                </div>
                              )}
                              {node.Method && (
                                <div>
                                  <dt>{t("Method")}</dt>
                                  <dd>{node.Method}</dd>
                                </div>
                              )}
                              {node.ObfsType && (
                                <div>
                                  <dt>{t("Obfuscation")}</dt>
                                  <dd>{node.ObfsType}</dd>
                                </div>
                              )}
                            </dl>
                          )}

                          <dl className="membership-facts">
                            <div>
                              <dt>{t("Traffic Used")}</dt>
                              <dd>{node.UsageLabel}</dd>
                            </div>
                            <div>
                              <dt>{t("Monthly Quota")}</dt>
                              <dd>{node.QuotaLabel}</dd>
                            </div>
                            <div>
                              <dt>{t("Reset Time")}</dt>
                              <dd>
                                <LocalTime dateTime={node.ResetAt} fallback={node.ResetLabel} />
                              </dd>
                            </div>
                            <div>
                              <dt>{t("Expiration")}</dt>
                              <dd>
                                {node.ExpirationAt ? (
                                  <LocalTime dateTime={node.ExpirationAt} fallback={node.ExpirationLabel} />
                                ) : (
                                  node.ExpirationLabel
                                )}
                              </dd>
                            </div>
                          </dl>

                          <div className="portal-node-uris">
                            <div className="portal-node-uris__header">
                              <h3>{t("Single-Node URI")}</h3>
                              <p className="form-help">
                                {t("Copy this URI to import only this node directly without using a subscription link.")}
                              </p>
                            </div>
                            {node.URIs && node.URIs.length > 0 ? (
                              <div className="user-access-credentials">
                                {node.URIs.map((item) => (
                                  <div key={item.URI} className="credential-row">
                                    <span className="protocol-badge">{item.Family}</span>
                                    <code>{item.URI}</code>
                                    <CopyButton value={item.URI} />
                                  </div>
                                ))}
                              </div>
                            ) : (
                              <p className="form-help">
                                {node.PendingApply
                                  ? t("Entrance is not available until topology is applied.")
                                  : t("No import URI is currently available for this node.")}
                              </p>
                            )}
                          </div>
                        </div>
                      </section>
                    ))}
                  </div>
                )}
              </>
            )}
          </>
        )}
      </AsyncState>
    </PortalLayout>
  );
};
