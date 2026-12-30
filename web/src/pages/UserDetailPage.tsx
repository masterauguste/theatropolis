import React, { useEffect, useMemo, useState } from "react";
import { Link, useNavigate, useParams } from "react-router-dom";
import { ApiError } from "../api/client";
import type { UserPlanSubscriptionView } from "../api/types";
import { AppLayout } from "../components/AppLayout";
import { AsyncState } from "../components/AsyncState";
import { ConfirmButton } from "../components/ConfirmButton";
import { CopyButton } from "../components/CopyButton";
import { DailyUsageTable } from "../components/DailyUsageTable";
import { LocalTime } from "../components/LocalTime";
import { Modal } from "../components/Modal";
import { SelectBox } from "../components/SelectBox";
import { useApp, useDirtyForm } from "../context/AppContext";
import { usePageData } from "../hooks/usePageData";

export const UserDetailPage: React.FC = () => {
  const { userId = "" } = useParams();
  const navigate = useNavigate();
  const { t, countLabel, submitMutation, showToast } = useApp();
  const { data, loading, error, reload } = usePageData(`/users/${encodeURIComponent(userId)}`);
  const user = data?.EndUser;

  const [renameName, setRenameName] = useState("");
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [pageError, setPageError] = useState("");
  const [busy, setBusy] = useState("");

  // Modals
  const [activePlan, setActivePlan] = useState<UserPlanSubscriptionView | null>(null);
  const [assignOpen, setAssignOpen] = useState(false);
  const [resetAllCredsOpen, setResetAllCredsOpen] = useState(false);
  const [resetLoginOpen, setResetLoginOpen] = useState(false);
  const [resetTokenOpen, setResetTokenOpen] = useState(false);

  // Plan subscription manage drafts
  const [expiryMode, setExpiryMode] = useState<"none" | "finite">("none");
  const [expiryValue, setExpiryValue] = useState("1");
  const [expiryUnit, setExpiryUnit] = useState("months");
  const [extendValue, setExtendValue] = useState("1");
  const [extendUnit, setExtendUnit] = useState("months");
  const [modalError, setModalError] = useState("");

  // Manage user plans modal state (multi-select add/remove)
  const [assignSearch, setAssignSearch] = useState("");
  const [initialPlanIds, setInitialPlanIds] = useState<Set<string>>(() => new Set());
  const [selectedPlanIds, setSelectedPlanIds] = useState<Record<string, boolean>>({});
  const [assignExpMode, setAssignExpMode] = useState<"none" | "finite">("none");
  const [assignSubValue, setAssignSubValue] = useState("1");
  const [assignSubUnit, setAssignSubUnit] = useState("months");

  useEffect(() => {
    if (!user) return;
    setRenameName(user.Name);
    if (activePlan) {
      const updated =
        (user.AssignedPlans || []).find((p) => p.SubscriptionID === activePlan.SubscriptionID) || null;
      setActivePlan(updated);
      if (updated) {
        setExpiryMode(updated.ExpirationMode === "finite" ? "finite" : "none");
        setExpiryValue(updated.SubscriptionValue || "1");
        setExpiryUnit(updated.SubscriptionUnit || "months");
      }
    }
  }, [user]);

  useDirtyForm("user-rename", Boolean(user && renameName.trim() !== user.Name));

  const runAction = async (
    key: string,
    url: string,
    fields: Record<string, string>,
    options?: { onDone?: () => void; followRedirect?: boolean; modalTarget?: boolean },
  ) => {
    if (busy) return;
    setBusy(key);
    if (options?.modalTarget) setModalError("");
    else setPageError("");
    try {
      const res = await submitMutation(url, fields);
      if (options?.followRedirect && res.redirect) {
        navigate(res.redirect);
        return;
      }
      options?.onDone?.();
      showToast(res.notice || t("Saved."));
      await reload();
    } catch (err) {
      const msg = err instanceof ApiError ? err.message : t("Request failed.");
      if (options?.modalTarget) setModalError(msg);
      else setPageError(msg);
    } finally {
      setBusy("");
    }
  };

  const openPlanModal = (sub: UserPlanSubscriptionView) => {
    setActivePlan(sub);
    setExpiryMode(sub.ExpirationMode === "finite" ? "finite" : "none");
    setExpiryValue(sub.SubscriptionValue || "1");
    setExpiryUnit(sub.SubscriptionUnit || "months");
    setExtendValue("1");
    setExtendUnit("months");
    setModalError("");
  };

  const assignedPlans = user?.AssignedPlans || [];
  const availablePlans = user?.AvailablePlans || [];
  const hasAnyAccess = assignedPlans.length > 0 || (user?.AssignedAccess?.length || 0) > 0;

  const openAssignModal = () => {
    const initialSet = new Set<string>();
    const initialMap: Record<string, boolean> = {};
    for (const sub of assignedPlans) {
      initialSet.add(sub.PlanID);
      initialMap[sub.PlanID] = true;
    }
    setAssignSearch("");
    setInitialPlanIds(initialSet);
    setSelectedPlanIds(initialMap);
    setAssignExpMode("none");
    setAssignSubValue("1");
    setAssignSubUnit("months");
    setModalError("");
    setAssignOpen(true);
  };

  const allPlanItems = useMemo(() => {
    const items: Array<{
      PlanID: string;
      Name: string;
      Initial: string;
      Tone: string;
      QuotaLabel: string;
      NodeCount: number;
      AssignedSub?: UserPlanSubscriptionView;
    }> = [];
    for (const sub of assignedPlans) {
      items.push({
        PlanID: sub.PlanID,
        Name: sub.PlanName,
        Initial: sub.Initial,
        Tone: sub.Tone,
        QuotaLabel: sub.QuotaLabel,
        NodeCount: sub.Nodes?.length || 0,
        AssignedSub: sub,
      });
    }
    for (const opt of availablePlans) {
      items.push({
        PlanID: opt.PlanID,
        Name: opt.Name,
        Initial: opt.Initial,
        Tone: opt.Tone,
        QuotaLabel: opt.QuotaLabel,
        NodeCount: opt.NodeCount,
      });
    }
    items.sort((a, b) => {
      const aPinned = initialPlanIds.has(a.PlanID) ? 0 : 1;
      const bPinned = initialPlanIds.has(b.PlanID) ? 0 : 1;
      if (aPinned !== bPinned) return aPinned - bPinned;
      return a.Name.toLocaleLowerCase().localeCompare(b.Name.toLocaleLowerCase());
    });
    return items;
  }, [assignedPlans, availablePlans, initialPlanIds]);

  const filteredPlanItems = useMemo(() => {
    const q = assignSearch.trim().toLocaleLowerCase();
    if (!q) return allPlanItems;
    return allPlanItems.filter((item) => `${item.Name} ${item.QuotaLabel}`.toLocaleLowerCase().includes(q));
  }, [allPlanItems, assignSearch]);

  const planDiff = useMemo(() => {
    const checkedIds: string[] = [];
    let added = 0;
    let removed = 0;
    for (const item of allPlanItems) {
      const isChecked = Boolean(selectedPlanIds[item.PlanID]);
      const wasAssigned = initialPlanIds.has(item.PlanID);
      if (isChecked) {
        checkedIds.push(item.PlanID);
        if (!wasAssigned) added++;
      } else if (wasAssigned) {
        removed++;
      }
    }
    return { checkedIds, added, removed };
  }, [allPlanItems, selectedPlanIds, initialPlanIds]);

  return (
    <AppLayout activeNav="users">
      <AsyncState loading={loading} error={error} onRetry={() => void reload()}>
        {user && (
          <>
            <nav className="breadcrumbs" aria-label={t("Breadcrumb")}>
              <Link to="/users">{t("Users")}</Link>
              <span aria-hidden="true">/</span>
              <span>{user.Name}</span>
            </nav>

            <header className="page-header user-page-header">
              <div>
                <p className="eyebrow">{t("Global user")}</p>
                <h1>{user.Name}</h1>
              </div>
              <div className="page-header__actions">
                <Link className="button button--secondary" to={`/users/${encodeURIComponent(user.ID)}/subscription/nodes`}>
                  {t("Subscription")}
                </Link>
                {hasAnyAccess && (
                  <button
                    type="button"
                    className="button button--danger"
                    onClick={() => {
                      setModalError("");
                      setResetAllCredsOpen(true);
                    }}
                  >
                    {t("Reset all credentials")}
                  </button>
                )}
              </div>
            </header>

            {pageError && (
              <div className="notice notice--error" role="alert">
                {pageError}
              </div>
            )}

            <section className="panel user-login-panel">
              <div className="panel__header">
                <div>
                  <h2>{t("User login")}</h2>
                  {user.Login.LoginUsername && <p>{user.Login.LoginUsername}</p>}
                </div>
                <span className={`membership-status membership-status--${user.Login.StatusClass}`}>
                  {user.Login.StatusLabel}
                </span>
              </div>

              {user.Login.Invitation && (
                <div className="credential-row user-invitation-result">
                  <span className="protocol-badge">{t("Invite")}</span>
                  <code>{user.Login.Invitation.URL}</code>
                  <CopyButton value={user.Login.Invitation.URL} />
                  <small>
                    {t("Expires")} <LocalTime dateTime={user.Login.Invitation.ExpiresAt} />
                  </small>
                </div>
              )}

              {user.Login.Claimed ? (
                <div className="panel__actions">
                  <button
                    type="button"
                    className="button button--danger"
                    onClick={() => {
                      setModalError("");
                      setResetLoginOpen(true);
                    }}
                  >
                    {t("Reset Login")}
                  </button>
                </div>
              ) : user.Login.InvitationReady ? (
                <div className="panel__actions">
                  <button
                    type="button"
                    className="button button--danger"
                    onClick={() => {
                      setModalError("");
                      setResetTokenOpen(true);
                    }}
                  >
                    {t("Reset Registration Token")}
                  </button>
                  <span className="form-help">
                    {t("Registration link expires")} <LocalTime dateTime={user.Login.InviteExpiresAt} />
                  </span>
                </div>
              ) : (
                <div className="panel__actions">
                  <button
                    type="button"
                    className="button button--primary"
                    disabled={Boolean(busy)}
                    onClick={() =>
                      void runAction("invite", `/users/${encodeURIComponent(user.ID)}/login/invitation`, {
                        confirm_reset: "",
                      })
                    }
                  >
                    {t("Create Registration Link")}
                  </button>
                </div>
              )}
            </section>

            <section className="panel daily-usage-panel">
              <div className="panel__header">
                <h2>{t("Daily Traffic")}</h2>
                <span className="panel__count">{t("Last 30 Days")}</span>
              </div>
              <DailyUsageTable days={user.DailyUsage} showPerNode />
            </section>

            <section className="panel user-access-panel">
              <div className="panel__header">
                <h2>{t("Assigned plans")}</h2>
                <div className="user-access-panel__actions">
                  <span className="panel__count">{countLabel(assignedPlans.length, "plan")}</span>
                  {user.PlanCount > 0 && (
                    <button type="button" className="button button--primary button--small" onClick={openAssignModal}>
                      {assignedPlans.length > 0 ? t("Manage plans") : t("Assign plans")}
                    </button>
                  )}
                </div>
              </div>

              {user.PlanCount > 0 ? (
                assignedPlans.length > 0 ? (
                  <div className="user-plan-grid" aria-label={t("Assigned plans")}>
                    {assignedPlans.map((sub) => (
                      <button
                        key={sub.SubscriptionID}
                        type="button"
                        className="user-plan-card"
                        onClick={() => openPlanModal(sub)}
                      >
                        <div className="user-plan-card__top">
                          <span className={`node-role-chip__mark node-role-chip__mark--${sub.Tone}`} aria-hidden="true">
                            {sub.Initial}
                          </span>
                          <span className="user-plan-card__title">
                            <strong>{sub.PlanName}</strong>
                            <small>
                              {sub.UsageLabel} / {sub.QuotaLabel}
                            </small>
                          </span>
                          <span className={`membership-status membership-status--${sub.StatusClass}`}>
                            {sub.StatusLabel}
                          </span>
                        </div>

                        {sub.QuotaBytes > 0 && (
                          <div className="plan-progress" aria-hidden="true">
                            <div
                              className={`plan-progress__fill ${
                                sub.StatusClass === "warning" ? "plan-progress__fill--warning" : ""
                              }`}
                              style={{ width: `${Math.min(100, Math.max(0, sub.UsagePercent))}%` }}
                            />
                          </div>
                        )}

                        <div className="user-plan-card__meta">
                          <span>
                            {t("Reset time")}: <LocalTime dateTime={sub.ResetAt} fallback={sub.ResetLabel} />
                          </span>
                          <span>
                            {t("Expiration")}:{" "}
                            {sub.ExpirationAt ? (
                              <LocalTime dateTime={sub.ExpirationAt} fallback={sub.ExpirationLabel} />
                            ) : (
                              sub.ExpirationLabel
                            )}
                          </span>
                        </div>

                        {sub.Nodes && sub.Nodes.length > 0 && (
                          <div className="plan-node-tags">
                            {sub.Nodes.map((n) => (
                              <span key={n.ProxyID} className="plan-node-tag plan-node-tag--static">
                                <span className="plan-node-tag__name">{n.ProxyName}</span>
                                <span className="multiplier-badge">{n.MultiplierLabel}</span>
                              </span>
                            ))}
                          </div>
                        )}
                      </button>
                    ))}
                  </div>
                ) : (
                  <div className="panel__empty panel__empty--action">
                    <strong>{t("No plans assigned yet.")}</strong>
                    <button type="button" className="button button--primary" onClick={openAssignModal}>
                      {t("Assign plans")}
                    </button>
                  </div>
                )
              ) : (
                <div className="user-access-empty">
                  <span className="node-role-chip__add" aria-hidden="true">
                    0
                  </span>
                  <div>
                    <strong>{t("No plans exist yet")}</strong>
                    <p>{t("Create a Plan before assigning access to users.")}</p>
                    <Link className="button-link" to="/plans">
                      {t("Create plan")}
                    </Link>
                  </div>
                </div>
              )}
            </section>

            <div className="split-panels">
              <section className="panel">
                <div className="panel__header">
                  <h2>{t("Rename")}</h2>
                </div>
                <form
                  className="inline-form"
                  onSubmit={(e) => {
                    e.preventDefault();
                    void runAction("rename", `/users/${encodeURIComponent(user.ID)}/rename`, {
                      name: renameName.trim(),
                    });
                  }}
                  noValidate
                >
                  <input value={renameName} onChange={(e) => setRenameName(e.target.value)} required />
                  <button className="button button--secondary" type="submit" disabled={Boolean(busy)}>
                    {t("Rename")}
                  </button>
                </form>
              </section>

              <section className="panel panel--danger">
                <div className="panel__header">
                  <div>
                    <h2>{t("Delete user")}</h2>
                    <p>{t("Immediately revokes this user's access to every active Proxy Node.")}</p>
                  </div>
                </div>
                <form
                  onSubmit={(e) => {
                    e.preventDefault();
                    if (!confirmDelete) return;
                    void runAction(
                      "delete-user",
                      `/users/${encodeURIComponent(user.ID)}/delete`,
                      { confirm_delete: "yes" },
                      { followRedirect: true },
                    );
                  }}
                  noValidate
                >
                  <label className="danger-confirm">
                    <input
                      type="checkbox"
                      checked={confirmDelete}
                      onChange={(e) => setConfirmDelete(e.target.checked)}
                      required
                    />
                    <span>{t("Delete this user and all Proxy Node access.")}</span>
                  </label>
                  <button
                    className="button button--danger"
                    type="submit"
                    disabled={!confirmDelete || Boolean(busy)}
                  >
                    {t("Delete user")}
                  </button>
                </form>
              </section>
            </div>

            {/* Manage assigned Plan subscription modal */}
            <Modal
              open={Boolean(activePlan)}
              onClose={() => setActivePlan(null)}
              eyebrow={t("Assigned plans")}
              title={activePlan?.PlanName || ""}
              className="user-access-dialog"
              footer={
                activePlan && (
                  <>
                    <Link className="button button--secondary" to="/plans">
                      {t("Manage in Plans")}
                    </Link>
                    <ConfirmButton
                      label={t("Remove plan")}
                      confirmLabel={t("Confirm remove")}
                      className="button button--danger"
                      confirmClassName="button button--danger"
                      disabled={Boolean(busy)}
                      onConfirm={() =>
                        void runAction(
                          "remove-plan",
                          `/plan-subscriptions/${encodeURIComponent(activePlan.SubscriptionID)}/remove`,
                          { return_to: "user" },
                          { modalTarget: true, onDone: () => setActivePlan(null) },
                        )
                      }
                    />
                    <button type="button" className="button button--secondary" onClick={() => setActivePlan(null)}>
                      {t("Close")}
                    </button>
                  </>
                )
              }
            >
              {activePlan && (
                <div className="modal__body stack">
                  {modalError && (
                    <div className="notice notice--error" role="alert">
                      {modalError}
                    </div>
                  )}

                  {activePlan.QuotaBytes > 0 && (
                    <div className="plan-progress" aria-hidden="true">
                      <div
                        className={`plan-progress__fill ${
                          activePlan.StatusClass === "warning" ? "plan-progress__fill--warning" : ""
                        }`}
                        style={{ width: `${Math.min(100, Math.max(0, activePlan.UsagePercent))}%` }}
                      />
                    </div>
                  )}

                  <dl className="membership-facts">
                    <div>
                      <dt>{t("Shared traffic used")}</dt>
                      <dd>{activePlan.UsageLabel}</dd>
                    </div>
                    <div>
                      <dt>{t("Monthly quota")}</dt>
                      <dd>{activePlan.QuotaLabel}</dd>
                    </div>
                    <div>
                      <dt>{t("Reset time")}</dt>
                      <dd>
                        <LocalTime dateTime={activePlan.ResetAt} fallback={activePlan.ResetLabel} />
                      </dd>
                    </div>
                    <div>
                      <dt>{t("Expiration")}</dt>
                      <dd>
                        {activePlan.ExpirationAt ? (
                          <LocalTime dateTime={activePlan.ExpirationAt} fallback={activePlan.ExpirationLabel} />
                        ) : (
                          activePlan.ExpirationLabel
                        )}
                      </dd>
                    </div>
                  </dl>

                  <form
                    className="stack membership-plan-editor"
                    onSubmit={(e) => {
                      e.preventDefault();
                      void runAction(
                        "update-expiry",
                        `/plan-subscriptions/${encodeURIComponent(activePlan.SubscriptionID)}/expiry`,
                        {
                          return_to: "user",
                          expiration_mode: expiryMode,
                          subscription_value: expiryMode === "finite" ? expiryValue : "",
                          subscription_unit: expiryMode === "finite" ? expiryUnit : "",
                        },
                        { modalTarget: true },
                      );
                    }}
                    noValidate
                  >
                    <label className="field">
                      <span>{t("Expiration")}</span>
                      <SelectBox
                        searchable={false}
                        value={expiryMode}
                        onChange={(v) => setExpiryMode(v === "finite" ? "finite" : "none")}
                        options={[
                          { value: "none", label: t("No expiration") },
                          { value: "finite", label: t("Fixed duration") },
                        ]}
                      />
                    </label>
                    {expiryMode === "finite" && (
                      <div className="membership-extension">
                        <label className="field">
                          <span>{t("Duration")}</span>
                          <input
                            type="number"
                            min={1}
                            max={52560000}
                            value={expiryValue}
                            onChange={(e) => setExpiryValue(e.target.value)}
                            required
                          />
                        </label>
                        <label className="field">
                          <span>{t("Unit")}</span>
                          <SelectBox
                            searchable={false}
                            value={expiryUnit}
                            onChange={setExpiryUnit}
                            options={[
                              { value: "minutes", label: t("Minutes") },
                              { value: "hours", label: t("Hours") },
                              { value: "days", label: t("Days") },
                              { value: "months", label: t("Calendar months") },
                            ]}
                          />
                        </label>
                      </div>
                    )}
                    <button className="button button--secondary" type="submit" disabled={Boolean(busy)}>
                      {t("Update expiration")}
                    </button>
                  </form>

                  <section className="membership-maintenance">
                    <h3>{t("Access maintenance")}</h3>
                    {activePlan.CanExtend && (
                      <form
                        className="membership-extension"
                        onSubmit={(e) => {
                          e.preventDefault();
                          void runAction(
                            "extend-sub",
                            `/plan-subscriptions/${encodeURIComponent(activePlan.SubscriptionID)}/extend`,
                            {
                              return_to: "user",
                              extension_value: extendValue,
                              extension_unit: extendUnit,
                            },
                            { modalTarget: true },
                          );
                        }}
                        noValidate
                      >
                        <label className="field">
                          <span>{t("Extend by")}</span>
                          <input
                            type="number"
                            min={1}
                            max={52560000}
                            value={extendValue}
                            onChange={(e) => setExtendValue(e.target.value)}
                            required
                          />
                        </label>
                        <label className="field">
                          <span>{t("Unit")}</span>
                          <SelectBox
                            searchable={false}
                            value={extendUnit}
                            onChange={setExtendUnit}
                            options={[
                              { value: "minutes", label: t("Minutes") },
                              { value: "hours", label: t("Hours") },
                              { value: "days", label: t("Days") },
                              { value: "months", label: t("Calendar months") },
                            ]}
                          />
                        </label>
                        <button className="button button--secondary" type="submit" disabled={Boolean(busy)}>
                          {t("Extend subscription")}
                        </button>
                      </form>
                    )}

                    <div className="membership-maintenance__actions">
                      <button
                        type="button"
                        className="button button--secondary"
                        disabled={Boolean(busy)}
                        onClick={() =>
                          void runAction(
                            "reset-traffic",
                            `/plan-subscriptions/${encodeURIComponent(activePlan.SubscriptionID)}/traffic-reset`,
                            { return_to: "user" },
                            { modalTarget: true },
                          )
                        }
                      >
                        {t("Reset traffic")}
                      </button>
                      <ConfirmButton
                        label={t("Reset plan credentials")}
                        confirmLabel={t("Confirm reset")}
                        className="button button--danger"
                        confirmClassName="button button--danger"
                        disabled={Boolean(busy)}
                        onConfirm={() =>
                          void runAction(
                            "reset-plan-creds",
                            `/plan-subscriptions/${encodeURIComponent(activePlan.SubscriptionID)}/credential-reset`,
                            { return_to: "user" },
                            { modalTarget: true },
                          )
                        }
                      />
                    </div>
                  </section>

                  <div>
                    <h3>{t("Included nodes & multipliers")}</h3>
                    <p className="form-help">{t("These values contain secrets. Copy them only to the intended user.")}</p>
                  </div>
                  {activePlan.Nodes && activePlan.Nodes.length > 0 ? (
                    <div className="stack">
                      {activePlan.Nodes.map((n) => (
                        <div key={n.ProxyID} className="user-plan-node-detail">
                          <div className="user-plan-node-detail__header">
                            <span className={`node-role-chip__mark node-role-chip__mark--${n.Tone}`} aria-hidden="true">
                              {n.Initial}
                            </span>
                            <div>
                              <Link to={n.ProxyURL}>
                                <strong>{n.ProxyName}</strong>
                              </Link>
                              <small>
                                {n.EntranceLabel} · {n.EntranceAgent}
                                {n.AuthUser ? ` · ${n.AuthUser}` : ""}
                              </small>
                            </div>
                            <span className="multiplier-badge">{n.MultiplierLabel}</span>
                          </div>
                          {n.URIs && n.URIs.length > 0 ? (
                            <div className="user-access-credentials">
                              {n.URIs.map((item) => (
                                <div key={item.URI} className="credential-row">
                                  <span className="protocol-badge">{item.Family}</span>
                                  <code>{item.URI}</code>
                                  <CopyButton value={item.URI} />
                                </div>
                              ))}
                            </div>
                          ) : (
                            <p className="form-help">
                              {t("Access is active, but no routable entrance address is available yet.")}
                            </p>
                          )}
                        </div>
                      ))}
                    </div>
                  ) : (
                    <div className="panel__empty">
                      <p>{t("No Proxy Nodes included yet.")}</p>
                    </div>
                  )}
                </div>
              )}
            </Modal>

            {/* Manage User Plans modal */}
            <Modal
              open={assignOpen}
              onClose={() => setAssignOpen(false)}
              eyebrow={t("Assigned plans")}
              title={t("Manage plans")}
              className="grant-access-dialog node-role-dialog"
            >
              <form
                onSubmit={(e) => {
                  e.preventDefault();
                  void runAction(
                    "sync-user-plans",
                    `/users/${encodeURIComponent(user.ID)}/plans`,
                    {
                      plan_ids_json: JSON.stringify(planDiff.checkedIds),
                      expiration_mode: planDiff.added > 0 ? assignExpMode : "none",
                      subscription_value: planDiff.added > 0 && assignExpMode === "finite" ? assignSubValue : "",
                      subscription_unit: planDiff.added > 0 && assignExpMode === "finite" ? assignSubUnit : "",
                    },
                    { modalTarget: true, onDone: () => setAssignOpen(false) },
                  );
                }}
                noValidate
              >
                <div className="modal__body stack">
                  {modalError && (
                    <div className="notice notice--error" role="alert">
                      {modalError}
                    </div>
                  )}
                  <section className="plan-node-picker">
                    <div className="plan-node-picker__header">
                      <h3>{t("Select plans")}</h3>
                      <span className="plan-checklist__summary">
                        <span>{countLabel(planDiff.checkedIds.length, "plan")}</span>
                        {planDiff.added > 0 && (
                          <em className="plan-checklist__delta plan-checklist__delta--add">+{planDiff.added}</em>
                        )}
                        {planDiff.removed > 0 && (
                          <em className="plan-checklist__delta plan-checklist__delta--remove">-{planDiff.removed}</em>
                        )}
                        {filteredPlanItems.length > 0 && (() => {
                          const allVisibleChecked = filteredPlanItems.every((opt) => Boolean(selectedPlanIds[opt.PlanID]));
                          return (
                            <button
                              type="button"
                              className="button-link checklist-select-all"
                              onClick={() =>
                                setSelectedPlanIds((prev) => {
                                  const next = { ...prev };
                                  for (const opt of filteredPlanItems) next[opt.PlanID] = !allVisibleChecked;
                                  return next;
                                })
                              }
                            >
                              {allVisibleChecked ? t("Deselect all") : t("Select all")}
                            </button>
                          );
                        })()}
                      </span>
                    </div>
                    <p className="form-help">
                      {t("Existing subscriptions keep their current usage, reset schedule, and expiration.")}
                    </p>
                    {allPlanItems.length > 4 && (
                      <label className="module-search">
                        <span className="sr-only">{t("Search plans")}</span>
                        <input
                          type="search"
                          value={assignSearch}
                          onChange={(e) => setAssignSearch(e.target.value)}
                          placeholder={t("Search plans")}
                          autoComplete="off"
                          autoFocus
                        />
                        {assignSearch && (
                          <button type="button" onClick={() => setAssignSearch("")} aria-label={t("Clear search")}>
                            ×
                          </button>
                        )}
                      </label>
                    )}
                    {filteredPlanItems.length > 0 ? (
                      <div className="plan-checklist__list" role="group" aria-label={t("Select plans")}>
                        {filteredPlanItems.map((opt) => {
                          const checked = Boolean(selectedPlanIds[opt.PlanID]);
                          const wasAssigned = initialPlanIds.has(opt.PlanID);
                          const rowState =
                            checked && !wasAssigned
                              ? "is-adding"
                              : !checked && wasAssigned
                                ? "is-removing"
                                : checked
                                  ? "is-checked"
                                  : "";
                          return (
                            <label key={opt.PlanID} className={`plan-checklist__row ${rowState}`.trim()}>
                              <input
                                type="checkbox"
                                checked={checked}
                                onChange={(e) =>
                                  setSelectedPlanIds((prev) => ({
                                    ...prev,
                                    [opt.PlanID]: e.target.checked,
                                  }))
                                }
                              />
                              <span className={`node-role-chip__mark node-role-chip__mark--${opt.Tone}`} aria-hidden="true">
                                {opt.Initial}
                              </span>
                              <span className="plan-checklist__copy">
                                <strong>{opt.Name}</strong>
                                <small>
                                  {opt.AssignedSub
                                    ? `${opt.AssignedSub.UsageLabel} / ${opt.QuotaLabel} · ${countLabel(opt.NodeCount, "node")}`
                                    : `${opt.QuotaLabel} · ${countLabel(opt.NodeCount, "node")}`}
                                </small>
                              </span>
                              <span className="plan-checklist__meta">
                                {checked && !wasAssigned && (
                                  <span className="plan-checklist__badge plan-checklist__badge--add">+ {t("Add")}</span>
                                )}
                                {!checked && wasAssigned && (
                                  <span className="plan-checklist__badge plan-checklist__badge--remove">
                                    {t("Will remove")}
                                  </span>
                                )}
                                {checked && wasAssigned && (
                                  <span className="plan-checklist__badge plan-checklist__badge--assigned">
                                    {t("Assigned")}
                                  </span>
                                )}
                                <span className="plan-checklist__box" aria-hidden="true">
                                  {checked ? "✓" : ""}
                                </span>
                              </span>
                            </label>
                          );
                        })}
                      </div>
                    ) : (
                      <p className="panel__empty">{t("No matching plans.")}</p>
                    )}
                  </section>

                  {planDiff.added > 0 && (
                    <section className="node-role-plan stack">
                      <h3>{t("Expiration for new assignments")}</h3>
                      <label className="field">
                        <span>{t("Expiration")}</span>
                        <SelectBox
                          searchable={false}
                          value={assignExpMode}
                          onChange={(v) => setAssignExpMode(v === "finite" ? "finite" : "none")}
                          options={[
                            { value: "none", label: t("No expiration") },
                            { value: "finite", label: t("Fixed duration") },
                          ]}
                        />
                      </label>
                      {assignExpMode === "finite" && (
                        <div className="membership-extension">
                          <label className="field">
                            <span>{t("Duration")}</span>
                            <input
                              type="number"
                              min={1}
                              max={52560000}
                              value={assignSubValue}
                              onChange={(e) => setAssignSubValue(e.target.value)}
                              required
                            />
                          </label>
                          <label className="field">
                            <span>{t("Unit")}</span>
                            <SelectBox
                              searchable={false}
                              value={assignSubUnit}
                              onChange={setAssignSubUnit}
                              options={[
                                { value: "minutes", label: t("Minutes") },
                                { value: "hours", label: t("Hours") },
                                { value: "days", label: t("Days") },
                                { value: "months", label: t("Calendar months") },
                              ]}
                            />
                          </label>
                        </div>
                      )}
                    </section>
                  )}
                </div>
                <footer className="modal__footer">
                  <button type="button" className="button button--secondary" onClick={() => setAssignOpen(false)}>
                    {t("Cancel")}
                  </button>
                  <button
                    type="submit"
                    className="button button--primary"
                    disabled={(planDiff.added === 0 && planDiff.removed === 0) || Boolean(busy)}
                  >
                    {busy === "sync-user-plans" ? t("Saving…") : t("Save changes")}
                  </button>
                </footer>
              </form>
            </Modal>

            {/* Confirm modals */}
            <Modal
              open={resetAllCredsOpen}
              onClose={() => setResetAllCredsOpen(false)}
              eyebrow={t("Global user")}
              title={t("Reset all credentials?")}
              size="compact"
              footer={
                <>
                  <button type="button" className="button button--secondary" onClick={() => setResetAllCredsOpen(false)}>
                    {t("Cancel")}
                  </button>
                  <button
                    type="button"
                    className="button button--danger"
                    disabled={Boolean(busy)}
                    onClick={() =>
                      void runAction(
                        "reset-all-creds",
                        `/users/${encodeURIComponent(user.ID)}/credentials/reset`,
                        { confirm_reset: "yes" },
                        { onDone: () => setResetAllCredsOpen(false) },
                      )
                    }
                  >
                    {t("Reset all credentials")}
                  </button>
                </>
              }
            >
              <div className="modal__body">
                <p>
                  {t("Every Proxy Node credential for %s will stop working immediately. The subscription link will not change.").replace(
                    "%s",
                    user.Name,
                  )}
                </p>
              </div>
            </Modal>

            <Modal
              open={resetLoginOpen}
              onClose={() => setResetLoginOpen(false)}
              eyebrow={t("User login")}
              title={t("Reset Login?")}
              size="compact"
              footer={
                <>
                  <button type="button" className="button button--secondary" onClick={() => setResetLoginOpen(false)}>
                    {t("Cancel")}
                  </button>
                  <button
                    type="button"
                    className="button button--danger"
                    disabled={Boolean(busy)}
                    onClick={() =>
                      void runAction(
                        "reset-login",
                        `/users/${encodeURIComponent(user.ID)}/login/invitation`,
                        { confirm_reset: "yes" },
                        { onDone: () => setResetLoginOpen(false) },
                      )
                    }
                  >
                    {t("Reset Login")}
                  </button>
                </>
              }
            >
              <div className="modal__body">
                <p>
                  {t("%s will be signed out everywhere. The current password will stop working and a new invitation will be created.").replace(
                    "%s",
                    user.Login.LoginUsername,
                  )}
                </p>
              </div>
            </Modal>

            <Modal
              open={resetTokenOpen}
              onClose={() => setResetTokenOpen(false)}
              eyebrow={t("User login")}
              title={t("Reset Registration Token?")}
              size="compact"
              footer={
                <>
                  <button type="button" className="button button--secondary" onClick={() => setResetTokenOpen(false)}>
                    {t("Cancel")}
                  </button>
                  <button
                    type="button"
                    className="button button--danger"
                    disabled={Boolean(busy)}
                    onClick={() =>
                      void runAction(
                        "reset-token",
                        `/users/${encodeURIComponent(user.ID)}/login/invitation`,
                        { confirm_reset: "yes" },
                        { onDone: () => setResetTokenOpen(false) },
                      )
                    }
                  >
                    {t("Reset Registration Token")}
                  </button>
                </>
              }
            >
              <div className="modal__body">
                <p>
                  {t("The current registration link will stop working immediately. A new single-use link valid for 24 hours will be created.")}
                </p>
              </div>
            </Modal>
          </>
        )}
      </AsyncState>
    </AppLayout>
  );
};
