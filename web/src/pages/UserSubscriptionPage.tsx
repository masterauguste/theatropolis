import React, { useState } from "react";
import { Link, useLocation, useParams } from "react-router-dom";
import { ApiError } from "../api/client";
import type { SubscriptionNodeView, UserSubscriptionPlanView } from "../api/types";
import { AppLayout } from "../components/AppLayout";
import { AsyncState } from "../components/AsyncState";
import { CopyButton } from "../components/CopyButton";
import { Modal } from "../components/Modal";
import { useApp } from "../context/AppContext";
import { usePageData } from "../hooks/usePageData";

export const UserSubscriptionPage: React.FC = () => {
  const { userId = "" } = useParams();
  const location = useLocation();
  const isAdminSub = location.pathname === "/subscriptions/admin";
  const url = isAdminSub ? "/subscriptions/admin" : `/users/${encodeURIComponent(userId)}/subscription/nodes`;

  const { t, countLabel, submitMutation } = useApp();
  const { data, loading, error, reload } = usePageData(url);

  const sub = data?.UserSubscription;
  const [resetPlanTarget, setResetPlanTarget] = useState<UserSubscriptionPlanView | null>(null);
  const [revokePlanTarget, setRevokePlanTarget] = useState<UserSubscriptionPlanView | null>(null);
  const [actionError, setActionError] = useState("");
  const [busy, setBusy] = useState(false);

  const runAction = async (endpoint: string, fields: Record<string, string>, onDone?: () => void) => {
    if (busy) return;
    setBusy(true);
    setActionError("");
    try {
      await submitMutation(endpoint, fields);
      onDone?.();
      await reload();
    } catch (err) {
      setActionError(err instanceof ApiError ? err.message : t("Request failed."));
    } finally {
      setBusy(false);
    }
  };

  const renderNodeRow = (node: SubscriptionNodeView, key: string, showMultiplierColumn = false) => (
    <article
      key={key}
      className={`subscription-node ${showMultiplierColumn ? "subscription-node--with-mult" : ""}`.trim()}
    >
      <span className="node-role-chip__mark" aria-hidden="true">
        {node.Initial}
      </span>
      <div>
        <strong>{node.Name}</strong>
        <small>
          {node.Protocol}
          {node.AgentName ? ` · ${node.AgentName}` : ""}
        </small>
      </div>
      {showMultiplierColumn && (
        <span className="subscription-node__mult">
          {node.MultiplierLabel && (
            <span className="multiplier-badge multiplier-badge--aligned">{node.MultiplierLabel}</span>
          )}
        </span>
      )}
      <div className="subscription-node__families">
        {node.URIs && node.URIs.length > 0
          ? node.URIs.map((item) => (
              <CopyButton
                key={item.URI}
                value={item.URI}
                label={`${t("Copy")} ${item.Family} URI`}
                className="button button--secondary button--small"
              />
            ))
          : (node.Addresses || []).map((addr) => <span key={addr}>{addr}</span>)}
      </div>
      <span className={`membership-status membership-status--${node.StatusCSS}`}>
        {node.Status}
      </span>
    </article>
  );

  const plans = sub?.Plans || [];

  return (
    <AppLayout activeNav={isAdminSub ? "subscriptions" : "users"}>
      <AsyncState loading={loading} error={error} onRetry={() => void reload()}>
        {sub && (
          <>
            <nav className="breadcrumbs" aria-label={t("Breadcrumb")}>
              {sub.System ? (
                <>
                  <Link to="/subscriptions">{t("Subscriptions")}</Link>
                  <span aria-hidden="true">/</span>
                  <span>{t("My Subscription")}</span>
                </>
              ) : (
                <>
                  <Link to="/users">{t("Users")}</Link>
                  <span aria-hidden="true">/</span>
                  <Link to={`/users/${encodeURIComponent(sub.UserID)}`}>{sub.UserName}</Link>
                  <span aria-hidden="true">/</span>
                  <span>{t("Subscription")}</span>
                </>
              )}
            </nav>

            <header className="page-header">
              <div>
                <p className="eyebrow">
                  {sub.System ? t("Administrator Subscription") : t("User Subscription")}
                </p>
                <h1>{sub.System ? t("My Subscription") : sub.UserName}</h1>
              </div>
              {!sub.System && (
                <div className="page-header__actions">
                  <Link className="button button--secondary" to={`/users/${encodeURIComponent(sub.UserID)}`}>
                    {t("Manage plans")}
                  </Link>
                </div>
              )}
            </header>

            {actionError && (
              <div className="notice notice--error" role="alert">
                {actionError}
              </div>
            )}

            {sub.System ? (
              <>
                <section className="panel subscription-links-panel">
                  <div className="panel__header">
                    <h2>{t("Subscription links")}</h2>
                    <span className={`membership-status membership-status--${sub.Enabled ? "active" : "disabled"}`}>
                      {sub.Enabled ? t("Active") : t("Inactive")}
                    </span>
                  </div>
                  {sub.Enabled ? (
                    <div className="subscription-link-grid">
                      <article>
                        <span className="protocol-badge">Clash</span>
                        <code>{sub.ClashURL}</code>
                        <CopyButton value={sub.ClashURL} />
                      </article>
                      <article>
                        <span className="protocol-badge">Surge</span>
                        <code>{sub.SurgeURL}</code>
                        <CopyButton value={sub.SurgeURL} />
                      </article>
                      <article>
                        <span className="protocol-badge">sing-box</span>
                        <code>{sub.SingBoxURL}</code>
                        <CopyButton value={sub.SingBoxURL} />
                      </article>
                    </div>
                  ) : (
                    <div className="panel__empty">
                      <strong>{t("No subscription link")}</strong>
                    </div>
                  )}
                </section>

                <section className="panel">
                  <div className="panel__header">
                    <h2>{t("Nodes")}</h2>
                    <span className="panel__count">{countLabel(sub.Nodes?.length || 0, "node")}</span>
                  </div>
                  {sub.Nodes && sub.Nodes.length > 0 ? (
                    <div className="subscription-node-list">
                      {sub.Nodes.map((node, idx) => renderNodeRow(node, `${node.AgentID}-${node.Name}-${idx}`))}
                    </div>
                  ) : (
                    <div className="panel__empty">
                      <strong>{t("No Node Access")}</strong>
                    </div>
                  )}
                </section>
              </>
            ) : plans.length > 0 ? (
              <div className="subscription-plan-stack">
                {plans.map((plan) => {
                  const planNodes = plan.Nodes || [];
                  return (
                    <section key={plan.SubscriptionID} className="panel subscription-links-panel">
                      <div className="panel__header">
                        <div className="plan-card__identity">
                          <span
                            className={`node-role-chip__mark node-role-chip__mark--${plan.Tone}`}
                            aria-hidden="true"
                          >
                            {plan.Initial}
                          </span>
                          <div>
                            <h2>{plan.PlanName}</h2>
                            <p className="plan-card__meta">
                              <span>
                                {plan.UsageLabel} / {plan.QuotaLabel}
                              </span>
                              <span>·</span>
                              <span>{countLabel(planNodes.length, "node")}</span>
                            </p>
                          </div>
                        </div>
                        <span className={`membership-status membership-status--${plan.StatusClass}`}>
                          {plan.StatusLabel}
                        </span>
                      </div>

                      {plan.Enabled ? (
                        <>
                          <div className="subscription-link-grid">
                            <article>
                              <span className="protocol-badge">Clash</span>
                              <code>{plan.ClashURL}</code>
                              <CopyButton value={plan.ClashURL} />
                            </article>
                            <article>
                              <span className="protocol-badge">Surge</span>
                              <code>{plan.SurgeURL}</code>
                              <CopyButton value={plan.SurgeURL} />
                            </article>
                            <article>
                              <span className="protocol-badge">sing-box</span>
                              <code>{plan.SingBoxURL}</code>
                              <CopyButton value={plan.SingBoxURL} />
                            </article>
                          </div>
                          <div className="panel__actions">
                            <button
                              type="button"
                              className="button button--danger button--small"
                              disabled={busy}
                              onClick={() => setResetPlanTarget(plan)}
                            >
                              {t("Reset subscription link")}
                            </button>
                            <button
                              type="button"
                              className="button button--danger button--small"
                              disabled={busy}
                              onClick={() => setRevokePlanTarget(plan)}
                            >
                              {t("Revoke link")}
                            </button>
                          </div>
                        </>
                      ) : (
                        <div className="panel__empty panel__empty--action">
                          <strong>{t("No subscription link")}</strong>
                          <button
                            type="button"
                            className="button button--primary"
                            disabled={busy}
                            onClick={() =>
                              void runAction(
                                `/plan-subscriptions/${encodeURIComponent(plan.SubscriptionID)}/subscription/token`,
                                {},
                              )
                            }
                          >
                            {t("Create subscription")}
                          </button>
                        </div>
                      )}

                      <div className="subscription-plan-group">
                        <div className="subscription-plan-group__header">
                          <h3>{t("Nodes")}</h3>
                          <span className="panel__count">{countLabel(planNodes.length, "node")}</span>
                        </div>
                        {planNodes.length > 0 ? (
                          <div className="subscription-node-list">
                            {planNodes.map((node, idx) =>
                              renderNodeRow(node, `${plan.SubscriptionID}-${node.AgentID}-${node.Name}-${idx}`, true),
                            )}
                          </div>
                        ) : (
                          <div className="panel__empty">
                            <strong>{t("No Proxy Nodes included yet.")}</strong>
                          </div>
                        )}
                      </div>
                    </section>
                  );
                })}
              </div>
            ) : (
              <section className="panel">
                <div className="panel__empty panel__empty--action">
                  <strong>{t("No plans assigned yet.")}</strong>
                  <Link className="button button--primary" to={`/users/${encodeURIComponent(sub.UserID)}`}>
                    {t("Assign plans")}
                  </Link>
                </div>
              </section>
            )}

            <Modal
              open={Boolean(resetPlanTarget)}
              onClose={() => setResetPlanTarget(null)}
              eyebrow={resetPlanTarget?.PlanName || t("Subscription link")}
              title={t("Reset subscription link?")}
              size="compact"
              footer={
                <>
                  <button type="button" className="button button--secondary" onClick={() => setResetPlanTarget(null)}>
                    {t("Cancel")}
                  </button>
                  <button
                    type="button"
                    className="button button--danger"
                    disabled={busy || !resetPlanTarget}
                    onClick={() => {
                      if (!resetPlanTarget) return;
                      void runAction(
                        `/plan-subscriptions/${encodeURIComponent(resetPlanTarget.SubscriptionID)}/subscription/reset`,
                        { confirm_reset: "yes" },
                        () => setResetPlanTarget(null),
                      );
                    }}
                  >
                    {t("Reset link and credentials")}
                  </button>
                </>
              }
            >
              <div className="modal__body">
                <p>
                  {t("The current subscription URLs and every Proxy Node credential for this user will stop working immediately.")}
                </p>
              </div>
            </Modal>

            <Modal
              open={Boolean(revokePlanTarget)}
              onClose={() => setRevokePlanTarget(null)}
              eyebrow={revokePlanTarget?.PlanName || t("Subscription link")}
              title={t("Revoke link")}
              size="compact"
              footer={
                <>
                  <button type="button" className="button button--secondary" onClick={() => setRevokePlanTarget(null)}>
                    {t("Cancel")}
                  </button>
                  <button
                    type="button"
                    className="button button--danger"
                    disabled={busy || !revokePlanTarget}
                    onClick={() => {
                      if (!revokePlanTarget) return;
                      void runAction(
                        `/plan-subscriptions/${encodeURIComponent(revokePlanTarget.SubscriptionID)}/subscription/revoke`,
                        {},
                        () => setRevokePlanTarget(null),
                      );
                    }}
                  >
                    {t("Revoke link")}
                  </button>
                </>
              }
            >
              <div className="modal__body">
                <p>{t("All three format links will stop working immediately.")}</p>
              </div>
            </Modal>
          </>
        )}
      </AsyncState>
    </AppLayout>
  );
};
