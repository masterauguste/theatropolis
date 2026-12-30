import React, { useEffect, useMemo, useState } from "react";
import { Link } from "react-router-dom";
import { ApiError } from "../api/client";
import type { PlanSubscriberView, PlanView } from "../api/types";
import { AppLayout } from "../components/AppLayout";
import { AsyncState } from "../components/AsyncState";
import { ConfirmButton } from "../components/ConfirmButton";
import { LocalTime } from "../components/LocalTime";
import { Modal } from "../components/Modal";
import { SelectBox } from "../components/SelectBox";
import { useApp } from "../context/AppContext";
import { usePageData } from "../hooks/usePageData";

function parseUTC8Input(val: string): number {
  if (!val) return Number.NaN;
  return Date.parse(`${val}${val.length === 16 ? ":00" : ""}+08:00`);
}

export const PlansPage: React.FC = () => {
  const { t, countLabel, submitMutation, showToast } = useApp();
  const { data, loading, error, reload } = usePageData("/plans");

  const [busy, setBusy] = useState("");
  const [modalError, setModalError] = useState("");

  // Create / Edit plan modal
  const [editorMode, setEditorMode] = useState<null | { kind: "create" } | { kind: "edit"; plan: PlanView }>(null);
  const [planName, setPlanName] = useState("");
  const [quotaMode, setQuotaMode] = useState<"unlimited" | "limited">("limited");
  const [quotaGiB, setQuotaGiB] = useState("100");
  const [nodeSearch, setNodeSearch] = useState("");
  const [selectedNodes, setSelectedNodes] = useState<Record<string, string>>({});

  // Delete plan modal
  const [deleteTarget, setDeleteTarget] = useState<PlanView | null>(null);
  const [confirmDelete, setConfirmDelete] = useState(false);

  // Assign user modal
  const [assignTarget, setAssignTarget] = useState<PlanView | null>(null);
  const [assignUserId, setAssignUserId] = useState("");
  const [assignExpMode, setAssignExpMode] = useState<"none" | "finite">("none");
  const [assignSubValue, setAssignSubValue] = useState("1");
  const [assignSubUnit, setAssignSubUnit] = useState("months");

  // Compensate plan modal
  const [compTarget, setCompTarget] = useState<PlanView | null>(null);
  const [compStart, setCompStart] = useState("");
  const [compEnd, setCompEnd] = useState("");
  const [compValue, setCompValue] = useState("1");
  const [compUnit, setCompUnit] = useState("days");
  const [compSearch, setCompSearch] = useState("");
  const [compSelected, setCompSelected] = useState<Record<string, boolean>>({});

  // Manage single subscriber modal
  const [manageSub, setManageSub] = useState<{ plan: PlanView; sub: PlanSubscriberView } | null>(null);
  const [extendValue, setExtendValue] = useState("1");
  const [extendUnit, setExtendUnit] = useState("months");
  const [expiryMode, setExpiryMode] = useState<"none" | "finite">("none");
  const [expiryValue, setExpiryValue] = useState("1");
  const [expiryUnit, setExpiryUnit] = useState("months");

  const plans = data?.Plans || [];
  const nodeOptions = data?.PlanNodeOptions || [];
  const userOptions = data?.PlanUserOptions || [];

  useEffect(() => {
    if (!manageSub || !data?.Plans) return;
    const updatedPlan = data.Plans.find((p) => p.ID === manageSub.plan.ID);
    const updatedSub = updatedPlan?.Subscribers?.find((s) => s.SubscriptionID === manageSub.sub.SubscriptionID);
    if (updatedPlan && updatedSub) {
      setManageSub({ plan: updatedPlan, sub: updatedSub });
      setExpiryMode(updatedSub.ExpirationMode === "finite" ? "finite" : "none");
      setExpiryValue(updatedSub.SubscriptionValue || "1");
      setExpiryUnit(updatedSub.SubscriptionUnit || "months");
    } else {
      setManageSub(null);
    }
  }, [data?.Plans]);

  const runAction = async (
    key: string,
    url: string,
    fields: Record<string, string | string[]>,
    onDone?: () => void,
  ) => {
    if (busy) return;
    setBusy(key);
    setModalError("");
    try {
      const res = await submitMutation(url, fields);
      onDone?.();
      showToast(res.notice || t("Saved."));
      await reload();
    } catch (err) {
      setModalError(err instanceof ApiError ? err.message : t("Request failed."));
    } finally {
      setBusy("");
    }
  };

  const openCreateModal = () => {
    setPlanName("");
    setQuotaMode("limited");
    setQuotaGiB("100");
    setNodeSearch("");
    setSelectedNodes({});
    setModalError("");
    setEditorMode({ kind: "create" });
  };

  const openEditModal = (plan: PlanView) => {
    setPlanName(plan.Name);
    setQuotaMode(plan.QuotaMode === "limited" ? "limited" : "unlimited");
    setQuotaGiB(plan.QuotaGiB || "100");
    setNodeSearch("");
    const map: Record<string, string> = {};
    for (const n of plan.Nodes || []) {
      map[n.ProxyID] = n.MultiplierInput || "1";
    }
    setSelectedNodes(map);
    setModalError("");
    setEditorMode({ kind: "edit", plan });
  };

  const openAssignModal = (plan: PlanView) => {
    setAssignTarget(plan);
    setAssignUserId("");
    setAssignExpMode("none");
    setAssignSubValue("1");
    setAssignSubUnit("months");
    setModalError("");
  };

  const openCompensateModal = (plan: PlanView) => {
    setCompTarget(plan);
    setCompStart(data?.PlanCompensationStart || "");
    setCompEnd(data?.PlanCompensationEnd || "");
    setCompValue("1");
    setCompUnit("days");
    setCompSearch("");
    const initial: Record<string, boolean> = {};
    for (const sub of plan.Subscribers || []) {
      if (sub.CanExtend) {
        initial[sub.SubscriptionID] = Boolean(sub.CompensationSelected);
      }
    }
    setCompSelected(initial);
    setModalError("");
  };

  const openManageSub = (plan: PlanView, sub: PlanSubscriberView) => {
    setManageSub({ plan, sub });
    setExtendValue("1");
    setExtendUnit("months");
    setExpiryMode(sub.ExpirationMode === "finite" ? "finite" : "none");
    setExpiryValue(sub.SubscriptionValue || "1");
    setExpiryUnit(sub.SubscriptionUnit || "months");
    setModalError("");
  };

  const applyCompRange = (nextStart: string, nextEnd: string) => {
    setCompStart(nextStart);
    setCompEnd(nextEnd);
    if (!compTarget) return;
    const s = parseUTC8Input(nextStart);
    const e = parseUTC8Input(nextEnd);
    const valid = Number.isFinite(s) && Number.isFinite(e) && s < e;
    const nextSel: Record<string, boolean> = {};
    for (const sub of compTarget.Subscribers || []) {
      if (!sub.CanExtend) continue;
      const subStart = Date.parse(sub.SubscriptionStartedAt || "");
      const subEnd = Date.parse(sub.SubscriptionEndsAfter || "");
      nextSel[sub.SubscriptionID] = valid && subStart < e && subEnd > s;
    }
    setCompSelected(nextSel);
  };

  const filteredNodeOptions = useMemo(() => {
    const q = nodeSearch.trim().toLocaleLowerCase();
    if (!q) return nodeOptions;
    return nodeOptions.filter((n) =>
      `${n.ProxyName} ${n.EntranceLabel} ${n.EntranceAgent}`.toLocaleLowerCase().includes(q),
    );
  }, [nodeOptions, nodeSearch]);

  const assignableUsers = useMemo(() => {
    if (!assignTarget) return [];
    const existing = new Set((assignTarget.Subscribers || []).map((s) => s.UserID));
    return userOptions.filter((u) => !existing.has(u.UserID));
  }, [assignTarget, userOptions]);

  const handleSavePlan = (e: React.FormEvent) => {
    e.preventDefault();
    if (!editorMode) return;
    const nodesPayload = Object.entries(selectedNodes).map(([proxyId, mult]) => ({
      proxy_node_id: proxyId,
      multiplier: mult.trim() === "" ? "1" : mult.trim(),
    }));
    const fields = {
      name: planName.trim(),
      quota_mode: quotaMode,
      monthly_quota_gib: quotaMode === "limited" ? quotaGiB.trim() : "",
      nodes_json: JSON.stringify(nodesPayload),
    };
    const url =
      editorMode.kind === "create"
        ? "/plans"
        : `/plans/${encodeURIComponent(editorMode.plan.ID)}/update`;
    void runAction("save-plan", url, fields, () => setEditorMode(null));
  };

  const selectedNodeCount = Object.keys(selectedNodes).length;

  return (
    <AppLayout activeNav="plans">
      <header className="page-header">
        <div>
          <p className="eyebrow">{t("Subscription plans")}</p>
          <h1>{t("Plans")}</h1>
        </div>
        <div className="page-header__actions">
          <button type="button" className="button button--primary" onClick={openCreateModal}>
            {t("Create plan")}
          </button>
        </div>
      </header>

      <AsyncState loading={loading} error={error} onRetry={() => void reload()}>
        {plans.length === 0 ? (
          <section className="panel">
            <div className="panel__empty panel__empty--action">
              <strong>{t("No plans yet")}</strong>
              <p className="form-help">
                {t("Create a Plan with a shared monthly traffic quota and Proxy Nodes, then assign it to users.")}
              </p>
              <button type="button" className="button button--primary" onClick={openCreateModal}>
                {t("Create plan")}
              </button>
            </div>
          </section>
        ) : (
          <div className="plan-list">
            {plans.map((plan) => (
              <section key={plan.ID} className="panel plan-card">
                <div className="panel__header plan-card__header">
                  <div className="plan-card__identity">
                    <span className={`node-role-chip__mark node-role-chip__mark--${plan.Tone}`} aria-hidden="true">
                      {plan.Initial}
                    </span>
                    <div>
                      <h2>{plan.Name}</h2>
                      <p className="plan-card__meta">
                        <span>{plan.QuotaLabel}</span>
                        <span>·</span>
                        <span>{countLabel(plan.Nodes?.length || 0, "node")}</span>
                        <span>·</span>
                        <span>{countLabel(plan.SubscriberCount, "subscriber")}</span>
                      </p>
                    </div>
                  </div>
                  <div className="plan-card__actions">
                    <button
                      type="button"
                      className="button button--secondary button--small"
                      onClick={() => openEditModal(plan)}
                    >
                      {t("Edit plan")}
                    </button>
                    <button
                      type="button"
                      className="button button--primary button--small"
                      onClick={() => openAssignModal(plan)}
                    >
                      {t("Assign user")}
                    </button>
                    {plan.FiniteSubscriberCount > 0 && (
                      <button
                        type="button"
                        className="button button--secondary button--small"
                        onClick={() => openCompensateModal(plan)}
                      >
                        {t("Compensate plan")}
                      </button>
                    )}
                    <button
                      type="button"
                      className="button button--danger button--small"
                      onClick={() => {
                        setDeleteTarget(plan);
                        setConfirmDelete(false);
                        setModalError("");
                      }}
                    >
                      {t("Delete plan")}
                    </button>
                  </div>
                </div>

                <div className="plan-card__section">
                  <h3 className="plan-card__subheading">{t("Included nodes & multipliers")}</h3>
                  {plan.Nodes && plan.Nodes.length > 0 ? (
                    <div className="plan-node-tags">
                      {plan.Nodes.map((n) => (
                        <Link key={n.ProxyID} to={n.ProxyURL} className="plan-node-tag">
                          <span className="plan-node-tag__name">{n.ProxyName}</span>
                          <span
                            className={`multiplier-badge ${
                              n.MultiplierMilli === 0
                                ? "multiplier-badge--free"
                                : n.MultiplierMilli !== 1000
                                  ? "multiplier-badge--weighted"
                                  : ""
                            }`}
                          >
                            {n.MultiplierLabel}
                          </span>
                        </Link>
                      ))}
                    </div>
                  ) : (
                    <p className="form-help plan-card__empty-inline">{t("No Proxy Nodes included yet.")}</p>
                  )}
                </div>

                <div className="plan-card__section">
                  <h3 className="plan-card__subheading">
                    {t("Subscribers")} ({plan.SubscriberCount})
                  </h3>
                  {plan.Subscribers && plan.Subscribers.length > 0 ? (
                    <div className="plan-subscriber-list">
                      {plan.Subscribers.map((sub) => (
                        <div key={sub.SubscriptionID} className="plan-subscriber-row">
                          <div className="plan-subscriber-row__user">
                            <span className="proxy-node-user-card__avatar" aria-hidden="true">
                              {sub.Initial}
                            </span>
                            <div>
                              <Link to={sub.UserURL} className="plan-subscriber-row__name">
                                {sub.UserName}
                              </Link>
                              <small>
                                {t("Reset time")}:{" "}
                                <LocalTime dateTime={sub.ResetAt} fallback={sub.ResetLabel} />
                                {" · "}
                                {t("Expiration")}:{" "}
                                {sub.ExpirationAt ? (
                                  <LocalTime dateTime={sub.ExpirationAt} fallback={sub.ExpirationLabel} />
                                ) : (
                                  sub.ExpirationLabel
                                )}
                              </small>
                            </div>
                          </div>

                          <div className="plan-subscriber-row__usage">
                            <div className="plan-progress__labels">
                              <strong>{sub.UsageLabel}</strong>
                              <span>/ {sub.QuotaLabel}</span>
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
                          </div>

                          <span className={`membership-status membership-status--${sub.StatusClass}`}>
                            {sub.StatusLabel}
                          </span>

                          <button
                            type="button"
                            className="button button--secondary button--small"
                            onClick={() => openManageSub(plan, sub)}
                          >
                            {t("Manage")}
                          </button>
                        </div>
                      ))}
                    </div>
                  ) : (
                    <p className="form-help plan-card__empty-inline">{t("No subscribers assigned yet.")}</p>
                  )}
                </div>
              </section>
            ))}
          </div>
        )}
      </AsyncState>

      {/* Create / Edit Plan Modal */}
      <Modal
        open={Boolean(editorMode)}
        onClose={() => setEditorMode(null)}
        eyebrow={t("Subscription plans")}
        title={editorMode?.kind === "edit" ? t("Edit plan") : t("Create plan")}
        className="grant-access-dialog"
      >
        <form onSubmit={handleSavePlan} noValidate>
          <div className="modal__body stack">
            {modalError && (
              <div className="notice notice--error" role="alert">
                {modalError}
              </div>
            )}

            <label className="field">
              <span>{t("Plan name")}</span>
              <input
                value={planName}
                onChange={(e) => setPlanName(e.target.value)}
                placeholder={t("e.g. Standard 200G")}
                required
                autoFocus
              />
            </label>

            <div className="membership-plan-fields">
              <label className="field">
                <span>{t("Shared monthly traffic quota")}</span>
                <SelectBox
                  searchable={false}
                  value={quotaMode}
                  onChange={(v) => setQuotaMode(v === "limited" ? "limited" : "unlimited")}
                  options={[
                    { value: "limited", label: t("Monthly limit") },
                    { value: "unlimited", label: t("Unlimited") },
                  ]}
                />
              </label>
              {quotaMode === "limited" && (
                <label className="field">
                  <span>{t("Monthly quota (GiB)")}</span>
                  <input
                    type="number"
                    min={1}
                    max={1000000}
                    value={quotaGiB}
                    onChange={(e) => setQuotaGiB(e.target.value)}
                    required
                  />
                </label>
              )}
            </div>

            <section className="plan-node-picker">
              <div className="plan-node-picker__header">
                <h3>{t("Included nodes & multipliers")}</h3>
                <span>{countLabel(selectedNodeCount, "node")}</span>
              </div>
              <p className="form-help">
                {t("Traffic multiplier applies to each node (e.g. 0.5 for half rate, 2 for double rate, 0 for free).")}
              </p>
              {nodeOptions.length > 0 ? (
                <>
                  {nodeOptions.length > 4 && (
                    <label className="module-search">
                      <span className="sr-only">{t("Search available Proxy Nodes")}</span>
                      <input
                        type="search"
                        value={nodeSearch}
                        onChange={(e) => setNodeSearch(e.target.value)}
                        placeholder={t("Search Nodes, protocols, or Agents")}
                      />
                      {nodeSearch && (
                        <button type="button" onClick={() => setNodeSearch("")} aria-label={t("Clear Node search")}>
                          ×
                        </button>
                      )}
                    </label>
                  )}
                  <div className="plan-node-picker__list">
                    {filteredNodeOptions.map((opt) => {
                      const checked = Object.prototype.hasOwnProperty.call(selectedNodes, opt.ProxyID);
                      return (
                        <div key={opt.ProxyID} className={`plan-node-picker__row ${checked ? "is-checked" : ""}`}>
                          <label className="plan-node-picker__check">
                            <input
                              type="checkbox"
                              checked={checked}
                              onChange={(e) => {
                                setSelectedNodes((prev) => {
                                  const next = { ...prev };
                                  if (e.target.checked) next[opt.ProxyID] = prev[opt.ProxyID] ?? "1";
                                  else delete next[opt.ProxyID];
                                  return next;
                                });
                              }}
                            />
                            <span className={`node-role-chip__mark node-role-chip__mark--${opt.Tone}`} aria-hidden="true">
                              {opt.Initial}
                            </span>
                            <span className="plan-node-picker__copy">
                              <strong>{opt.ProxyName}</strong>
                              <small>
                                {opt.EntranceLabel} · {opt.EntranceAgent}
                              </small>
                            </span>
                          </label>
                          {checked && (
                            <label className="plan-node-picker__mult">
                              <span className="sr-only">{t("Traffic multiplier")}</span>
                              <input
                                type="number"
                                min={0}
                                max={100}
                                step="0.01"
                                value={selectedNodes[opt.ProxyID] ?? "1"}
                                onChange={(e) =>
                                  setSelectedNodes((prev) => ({
                                    ...prev,
                                    [opt.ProxyID]: e.target.value,
                                  }))
                                }
                              />
                              <span>×</span>
                            </label>
                          )}
                        </div>
                      );
                    })}
                  </div>
                </>
              ) : (
                <p className="panel__empty">{t("No Proxy Nodes exist yet")}</p>
              )}
            </section>
          </div>
          <footer className="modal__footer">
            <button type="button" className="button button--secondary" onClick={() => setEditorMode(null)}>
              {t("Cancel")}
            </button>
            <button
              type="submit"
              className="button button--primary"
              disabled={!planName.trim() || Boolean(busy)}
            >
              {busy === "save-plan"
                ? t("Saving…")
                : editorMode?.kind === "edit"
                  ? t("Save plan")
                  : t("Create plan")}
            </button>
          </footer>
        </form>
      </Modal>

      {/* Assign User Modal */}
      <Modal
        open={Boolean(assignTarget)}
        onClose={() => setAssignTarget(null)}
        eyebrow={assignTarget?.Name || t("Subscription plans")}
        title={t("Assign user")}
        className="grant-access-dialog"
      >
        {assignTarget && assignableUsers.length > 0 ? (
          <form
            onSubmit={(e) => {
              e.preventDefault();
              if (!assignUserId) return;
              void runAction(
                "assign-plan",
                `/plans/${encodeURIComponent(assignTarget.ID)}/assign`,
                {
                  user_id: assignUserId,
                  expiration_mode: assignExpMode,
                  subscription_value: assignExpMode === "finite" ? assignSubValue : "",
                  subscription_unit: assignExpMode === "finite" ? assignSubUnit : "",
                  return_to: "plans",
                },
                () => setAssignTarget(null),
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
              <label className="field">
                <span>{t("End user")}</span>
                <SelectBox
                  value={assignUserId}
                  onChange={setAssignUserId}
                  placeholder={t("Search users")}
                  options={[
                    { value: "", label: t("Search users"), disabled: true },
                    ...assignableUsers.map((u) => ({ value: u.UserID, label: u.Label })),
                  ]}
                />
              </label>

              <div className="membership-plan-fields">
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
              </div>
            </div>
            <footer className="modal__footer">
              <button type="button" className="button button--secondary" onClick={() => setAssignTarget(null)}>
                {t("Cancel")}
              </button>
              <button
                type="submit"
                className="button button--primary"
                disabled={!assignUserId || Boolean(busy)}
              >
                {t("Assign plan")}
              </button>
            </footer>
          </form>
        ) : (
          <>
            <div className="modal__body">
              <div className="panel__empty panel__empty--action">
                <strong>{t("No users available.")}</strong>
                <Link className="button button--secondary" to="/users">
                  {t("Open Users")}
                </Link>
              </div>
            </div>
            <footer className="modal__footer">
              <button type="button" className="button button--secondary" onClick={() => setAssignTarget(null)}>
                {t("Close")}
              </button>
            </footer>
          </>
        )}
      </Modal>

      {/* Compensate Plan Modal */}
      <Modal
        open={Boolean(compTarget)}
        onClose={() => setCompTarget(null)}
        eyebrow={t("Subscription compensation")}
        title={compTarget?.Name || ""}
        className="grant-access-dialog"
      >
        {compTarget && (() => {
          const finiteSubs = (compTarget.Subscribers || []).filter((s) => s.CanExtend);
          const selectedIds = Object.entries(compSelected)
            .filter(([, checked]) => checked)
            .map(([id]) => id);
          const q = compSearch.trim().toLocaleLowerCase();
          const visible = finiteSubs.filter((s) => !q || s.UserName.toLocaleLowerCase().includes(q));
          return (
            <form
              onSubmit={(e) => {
                e.preventDefault();
                if (selectedIds.length === 0) return;
                void runAction(
                  "compensate-plan",
                  `/plans/${encodeURIComponent(compTarget.ID)}/compensate`,
                  {
                    outage_started_at: compStart,
                    outage_ended_at: compEnd,
                    compensation_value: compValue,
                    compensation_unit: compUnit,
                    subscription_ids: selectedIds,
                  },
                  () => setCompTarget(null),
                );
              }}
              noValidate
            >
              <div className="modal__body stack">
                {modalError && <div className="notice notice--error">{modalError}</div>}
                <div className="compensation-range">
                  <label className="field">
                    <span>{t("Outage started (UTC+8)")}</span>
                    <input
                      type="datetime-local"
                      value={compStart}
                      onChange={(e) => applyCompRange(e.target.value, compEnd)}
                      required
                    />
                  </label>
                  <label className="field">
                    <span>{t("Outage ended (UTC+8)")}</span>
                    <input
                      type="datetime-local"
                      value={compEnd}
                      onChange={(e) => applyCompRange(compStart, e.target.value)}
                      required
                    />
                  </label>
                </div>

                <div className="membership-extension">
                  <label className="field">
                    <span>{t("Compensation")}</span>
                    <input
                      type="number"
                      min={1}
                      max={52560000}
                      value={compValue}
                      onChange={(e) => setCompValue(e.target.value)}
                      required
                    />
                  </label>
                  <label className="field">
                    <span>{t("Unit")}</span>
                    <SelectBox
                      searchable={false}
                      value={compUnit}
                      onChange={setCompUnit}
                      options={[
                        { value: "minutes", label: t("Minutes") },
                        { value: "hours", label: t("Hours") },
                        { value: "days", label: t("Days") },
                        { value: "months", label: t("Calendar months") },
                      ]}
                    />
                  </label>
                </div>

                <section className="compensation-selector">
                  <div className="compensation-selector__header">
                    <h3>{t("Affected subscriptions")}</h3>
                    <strong>
                      {selectedIds.length} {t("selected")}
                    </strong>
                  </div>
                  <label className="module-search">
                    <span className="sr-only">{t("Search affected users")}</span>
                    <input
                      type="search"
                      value={compSearch}
                      onChange={(e) => setCompSearch(e.target.value)}
                      placeholder={t("Filter by user name")}
                    />
                    {compSearch && (
                      <button type="button" onClick={() => setCompSearch("")} aria-label={t("Clear affected-user search")}>
                        ×
                      </button>
                    )}
                  </label>
                  {visible.length > 0 ? (
                    <div className="compensation-candidates">
                      {visible.map((cand) => (
                        <label key={cand.SubscriptionID} className="compensation-candidate">
                          <input
                            type="checkbox"
                            checked={Boolean(compSelected[cand.SubscriptionID])}
                            onChange={(e) =>
                              setCompSelected((prev) => ({ ...prev, [cand.SubscriptionID]: e.target.checked }))
                            }
                          />
                          <span>
                            <strong>{cand.UserName}</strong>
                            <small>
                              {cand.StatusLabel} ·{" "}
                              {cand.ExpirationAt ? (
                                <LocalTime dateTime={cand.ExpirationAt} fallback={cand.ExpirationLabel} />
                              ) : (
                                cand.ExpirationLabel
                              )}
                            </small>
                          </span>
                        </label>
                      ))}
                    </div>
                  ) : (
                    <p className="form-help">{t("No finite subscriptions match this search.")}</p>
                  )}
                </section>
              </div>
              <footer className="modal__footer">
                <button type="button" className="button button--secondary" onClick={() => setCompTarget(null)}>
                  {t("Cancel")}
                </button>
                <button
                  type="submit"
                  className="button button--primary"
                  disabled={selectedIds.length === 0 || Boolean(busy)}
                >
                  {t("Add compensation")}
                </button>
              </footer>
            </form>
          );
        })()}
      </Modal>

      {/* Manage Subscriber Modal */}
      <Modal
        open={Boolean(manageSub)}
        onClose={() => setManageSub(null)}
        eyebrow={manageSub?.plan.Name || ""}
        title={manageSub?.sub.UserName || ""}
        className="user-access-dialog"
        footer={
          manageSub && (
            <>
              <Link className="button button--secondary" to={manageSub.sub.UserURL}>
                {t("Open User")}
              </Link>
              <ConfirmButton
                label={t("Remove plan")}
                confirmLabel={t("Confirm remove")}
                className="button button--danger"
                confirmClassName="button button--danger"
                disabled={Boolean(busy)}
                onConfirm={() =>
                  void runAction(
                    "remove-sub",
                    `/plan-subscriptions/${encodeURIComponent(manageSub.sub.SubscriptionID)}/remove`,
                    { return_to: "plans" },
                    () => setManageSub(null),
                  )
                }
              />
              <button type="button" className="button button--secondary" onClick={() => setManageSub(null)}>
                {t("Close")}
              </button>
            </>
          )
        }
      >
        {manageSub && (
          <div className="modal__body stack">
            {modalError && <div className="notice notice--error">{modalError}</div>}
            <dl className="membership-facts">
              <div>
                <dt>{t("Shared traffic used")}</dt>
                <dd>{manageSub.sub.UsageLabel}</dd>
              </div>
              <div>
                <dt>{t("Monthly quota")}</dt>
                <dd>{manageSub.sub.QuotaLabel}</dd>
              </div>
              <div>
                <dt>{t("Reset time")}</dt>
                <dd>
                  <LocalTime dateTime={manageSub.sub.ResetAt} fallback={manageSub.sub.ResetLabel} />
                </dd>
              </div>
              <div>
                <dt>{t("Expiration")}</dt>
                <dd>
                  {manageSub.sub.ExpirationAt ? (
                    <LocalTime dateTime={manageSub.sub.ExpirationAt} fallback={manageSub.sub.ExpirationLabel} />
                  ) : (
                    manageSub.sub.ExpirationLabel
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
                  `/plan-subscriptions/${encodeURIComponent(manageSub.sub.SubscriptionID)}/expiry`,
                  {
                    return_to: "plans",
                    expiration_mode: expiryMode,
                    subscription_value: expiryMode === "finite" ? expiryValue : "",
                    subscription_unit: expiryMode === "finite" ? expiryUnit : "",
                  },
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
              <button type="submit" className="button button--secondary" disabled={Boolean(busy)}>
                {t("Update expiration")}
              </button>
            </form>

            <section className="membership-maintenance">
              <h3>{t("Access maintenance")}</h3>
              {manageSub.sub.CanExtend && (
                <form
                  className="membership-extension"
                  onSubmit={(e) => {
                    e.preventDefault();
                    void runAction(
                      "extend-sub",
                      `/plan-subscriptions/${encodeURIComponent(manageSub.sub.SubscriptionID)}/extend`,
                      {
                        return_to: "plans",
                        extension_value: extendValue,
                        extension_unit: extendUnit,
                      },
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
                  <button type="submit" className="button button--secondary" disabled={Boolean(busy)}>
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
                      `/plan-subscriptions/${encodeURIComponent(manageSub.sub.SubscriptionID)}/traffic-reset`,
                      { return_to: "plans" },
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
                      `/plan-subscriptions/${encodeURIComponent(manageSub.sub.SubscriptionID)}/credential-reset`,
                      { return_to: "plans" },
                    )
                  }
                />
              </div>
            </section>
          </div>
        )}
      </Modal>

      {/* Delete Plan Modal */}
      <Modal
        open={Boolean(deleteTarget)}
        onClose={() => setDeleteTarget(null)}
        eyebrow={t("Subscription plans")}
        title={t("Delete plan")}
        size="compact"
      >
        {deleteTarget && (
          <form
            onSubmit={(e) => {
              e.preventDefault();
              if (!confirmDelete) return;
              void runAction(
                "delete-plan",
                `/plans/${encodeURIComponent(deleteTarget.ID)}/delete`,
                { confirm_delete: "yes" },
                () => setDeleteTarget(null),
              );
            }}
            noValidate
          >
            <div className="modal__body stack">
              {modalError && <div className="notice notice--error">{modalError}</div>}
              <p>
                <strong>{deleteTarget.Name}</strong>
              </p>
              <p className="form-help">
                {t("Deleting this plan immediately removes it from all subscribers and revokes the credentials granted by this plan.")}
              </p>
              <label className="danger-confirm">
                <input
                  type="checkbox"
                  checked={confirmDelete}
                  onChange={(e) => setConfirmDelete(e.target.checked)}
                  required
                />
                <span>{t("Delete this plan and revoke its subscriber access.")}</span>
              </label>
            </div>
            <footer className="modal__footer">
              <button type="button" className="button button--secondary" onClick={() => setDeleteTarget(null)}>
                {t("Cancel")}
              </button>
              <button
                type="submit"
                className="button button--danger"
                disabled={!confirmDelete || Boolean(busy)}
              >
                {t("Delete plan")}
              </button>
            </footer>
          </form>
        )}
      </Modal>
    </AppLayout>
  );
};
