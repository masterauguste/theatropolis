import React from "react";
import { Link } from "react-router-dom";
import { AsyncState } from "../components/AsyncState";
import { CopyButton } from "../components/CopyButton";
import { DailyUsageTable } from "../components/DailyUsageTable";
import { LocalTime } from "../components/LocalTime";
import { PortalLayout } from "../components/PortalLayout";
import { useApp } from "../context/AppContext";
import { usePageData } from "../hooks/usePageData";

export const PortalPage: React.FC = () => {
  const { t } = useApp();
  const { data, loading, error, reload } = usePageData("/portal");
  const portal = data?.EndUserPortal;

  return (
    <PortalLayout activeNav="overview" portal={portal}>
      <header className="page-header">
        <div>
          <p className="eyebrow">{t("User portal")}</p>
          <h1>{t("My Access")}</h1>
        </div>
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
            ) : (
              <>
                {!(portal.Plans && portal.Plans.length > 0) && (
                  <section className="panel subscription-links-panel">
                    <div className="panel__header">
                      <h2>{t("Configuration Subscriptions")}</h2>
                      {portal.Subscription?.Enabled ? (
                        <span className="membership-status membership-status--active">{t("Available")}</span>
                      ) : (
                        <span className="membership-status membership-status--disabled">{t("Unavailable")}</span>
                      )}
                    </div>
                    {portal.Subscription?.Enabled ? (
                      <div className="subscription-link-grid">
                        <article>
                          <span className="protocol-badge">Clash</span>
                          <code>{portal.Subscription.ClashURL}</code>
                          <CopyButton value={portal.Subscription.ClashURL} />
                        </article>
                        <article>
                          <span className="protocol-badge">Surge</span>
                          <code>{portal.Subscription.SurgeURL}</code>
                          <CopyButton value={portal.Subscription.SurgeURL} />
                        </article>
                        <article>
                          <span className="protocol-badge">sing-box</span>
                          <code>{portal.Subscription.SingBoxURL}</code>
                          <CopyButton value={portal.Subscription.SingBoxURL} />
                        </article>
                      </div>
                    ) : (
                      <div className="panel__empty">
                        <strong>{t("Configuration subscriptions are unavailable.")}</strong>
                      </div>
                    )}
                  </section>
                )}

                <section className="panel daily-usage-panel">
                  <div className="panel__header">
                    <h2>{t("Daily Traffic")}</h2>
                    <span className="panel__count">{t("Last 30 Days")}</span>
                  </div>
                  <DailyUsageTable days={portal.DailyUsage} />
                </section>

                {portal.Plans && portal.Plans.length > 0 ? (
                  <section className="panel">
                    <div className="panel__header">
                      <h2>{t("My plans")}</h2>
                      <div className="panel__header-actions">
                        <span className="panel__count">{portal.Plans.length}</span>
                        <Link className="button button--secondary button--small" to="/portal/nodes">
                          {t("View Nodes")}
                        </Link>
                      </div>
                    </div>
                    <div className="portal-plan-grid">
                      {portal.Plans.map((plan) => (
                        <article key={plan.SubscriptionID} className="portal-plan-card">
                          <header className="portal-plan-card__header">
                            <span
                              className={`node-role-chip__mark node-role-chip__mark--${plan.Tone}`}
                              aria-hidden="true"
                            >
                              {plan.Initial}
                            </span>
                            <div>
                              <strong>{plan.PlanName}</strong>
                              <small>
                                {plan.UsageLabel} / {plan.QuotaLabel}
                              </small>
                            </div>
                            <span className={`membership-status membership-status--${plan.StatusClass}`}>
                              {plan.StatusLabel}
                            </span>
                          </header>

                          {(plan.QuotaBytes ?? 0) > 0 && (
                            <div className="plan-progress" aria-hidden="true">
                              <div
                                className={`plan-progress__fill ${
                                  plan.StatusClass === "warning" ? "plan-progress__fill--warning" : ""
                                }`}
                                style={{ width: `${Math.min(100, Math.max(0, plan.UsagePercent))}%` }}
                              />
                            </div>
                          )}

                          <dl className="membership-facts">
                            <div>
                              <dt>{t("Shared traffic used")}</dt>
                              <dd>{plan.UsageLabel}</dd>
                            </div>
                            <div>
                              <dt>{t("Monthly Quota")}</dt>
                              <dd>{plan.QuotaLabel}</dd>
                            </div>
                            <div>
                              <dt>{t("Reset Time")}</dt>
                              <dd>
                                <LocalTime dateTime={plan.ResetAt} fallback={plan.ResetLabel} />
                              </dd>
                            </div>
                            <div>
                              <dt>{t("Expiration")}</dt>
                              <dd>
                                {plan.ExpirationAt ? (
                                  <LocalTime dateTime={plan.ExpirationAt} fallback={plan.ExpirationLabel} />
                                ) : (
                                  plan.ExpirationLabel
                                )}
                              </dd>
                            </div>
                          </dl>

                          {plan.SubscriptionEnabled ? (
                            <div className="portal-plan-subscriptions">
                              <div className="subscription-link-grid">
                                <article>
                                  <span className="protocol-badge">Clash</span>
                                  <code>{plan.ClashURL}</code>
                                  <CopyButton value={plan.ClashURL || ""} />
                                </article>
                                <article>
                                  <span className="protocol-badge">Surge</span>
                                  <code>{plan.SurgeURL}</code>
                                  <CopyButton value={plan.SurgeURL || ""} />
                                </article>
                                <article>
                                  <span className="protocol-badge">sing-box</span>
                                  <code>{plan.SingBoxURL}</code>
                                  <CopyButton value={plan.SingBoxURL || ""} />
                                </article>
                              </div>
                            </div>
                          ) : (
                            <p className="form-help">{t("Configuration subscriptions are unavailable.")}</p>
                          )}

                          {plan.Nodes && plan.Nodes.length > 0 && (
                            <div className="portal-plan-nodes">
                              {plan.Nodes.map((node) => (
                                <div key={`${plan.SubscriptionID}-${node.ID || node.Name}`} className="portal-plan-node-row">
                                  <div className="portal-plan-node-row__info">
                                    <strong>{node.Name}</strong>
                                    <small>
                                      {node.PendingApply
                                        ? t("Entrance is not available until topology is applied.")
                                        : `${node.Protocol} · ${node.EntranceAgent}`}
                                    </small>
                                  </div>
                                  <span className="portal-plan-node-row__mult">
                                    {node.MultiplierLabel && (
                                      <span className="multiplier-badge multiplier-badge--aligned">
                                        {node.MultiplierLabel}
                                      </span>
                                    )}
                                  </span>
                                  {node.URIs && node.URIs.length > 0 && (
                                    <div className="portal-plan-node-row__actions">
                                      {node.URIs.map((item) => (
                                        <CopyButton
                                          key={item.URI}
                                          value={item.URI}
                                          label={
                                            node.URIs && node.URIs.length === 1
                                              ? t("Copy URI")
                                              : `${t("Copy")} ${item.Family} URI`
                                          }
                                          className="button button--secondary button--small"
                                        />
                                      ))}
                                    </div>
                                  )}
                                </div>
                              ))}
                            </div>
                          )}
                        </article>
                      ))}
                    </div>
                  </section>
                ) : (
                  <section className="panel">
                    <div className="panel__header">
                      <h2>{t("Node Access")}</h2>
                      <div className="panel__header-actions">
                        <span className="panel__count">{portal.Nodes?.length || 0}</span>
                        <Link className="button button--secondary button--small" to="/portal/nodes">
                          {t("View Nodes")}
                        </Link>
                      </div>
                    </div>
                    {portal.Nodes && portal.Nodes.length > 0 ? (
                      <div className="portal-node-grid">
                        {portal.Nodes.map((node) => (
                          <article key={`${node.PlanSubscriptionID || "direct"}-${node.ID || node.Name}`} className="portal-node-card">
                            <header>
                              <span className={`node-role-chip__mark node-role-chip__mark--${node.Tone}`} aria-hidden="true">
                                {node.Initial}
                              </span>
                              <span>
                                <strong>{node.Name}</strong>
                                {node.PendingApply ? (
                                  <small>{t("Entrance is not available until topology is applied.")}</small>
                                ) : (
                                  <small>
                                    {node.Protocol} · {node.EntranceAgent}
                                  </small>
                                )}
                              </span>
                              <span className={`membership-status membership-status--${node.StatusClass}`}>
                                {node.StatusLabel}
                              </span>
                            </header>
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
                            {node.URIs && node.URIs.length > 0 && (
                              <footer className="portal-node-card__actions">
                                {node.URIs.map((item) => (
                                  <CopyButton
                                    key={item.URI}
                                    value={item.URI}
                                    label={
                                      node.URIs && node.URIs.length === 1
                                        ? t("Copy URI")
                                        : `${t("Copy")} ${item.Family} URI`
                                    }
                                  />
                                ))}
                              </footer>
                            )}
                          </article>
                        ))}
                      </div>
                    ) : (
                      <div className="panel__empty">
                        <strong>{t("No Proxy Nodes are assigned to this account yet.")}</strong>
                      </div>
                    )}
                  </section>
                )}
              </>
            )}
          </>
        )}
      </AsyncState>
    </PortalLayout>
  );
};
