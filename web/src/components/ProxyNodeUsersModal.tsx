import React, { useEffect, useMemo, useState } from "react";
import { Link } from "react-router-dom";
import { ApiError } from "../api/client";
import type { NodeUserAccessView, ProxyNodeDetailView } from "../api/types";
import { ConfirmButton } from "./ConfirmButton";
import { LocalTime } from "./LocalTime";
import { Modal } from "./Modal";
import { SelectBox } from "./SelectBox";
import { useApp } from "../context/AppContext";

interface ProxyNodeUsersModalProps {
  open: boolean;
  node: ProxyNodeDetailView;
  onClose: () => void;
  onReload: () => Promise<void>;
}

function parseUTC8Input(val: string): number {
  if (!val) return Number.NaN;
  return Date.parse(`${val}${val.length === 16 ? ":00" : ""}+08:00`);
}

function userAccessKey(u: NodeUserAccessView): string {
  return `${u.PlanSubscriptionID || "direct"}-${u.UserID}`;
}

export const ProxyNodeUsersModal: React.FC<ProxyNodeUsersModalProps> = ({
  open,
  node,
  onClose,
  onReload,
}) => {
  const { t, countLabel, submitMutation, showToast } = useApp();

  const [subModal, setSubModal] = useState<
    | { kind: "roster" }
    | { kind: "user"; user: NodeUserAccessView }
    | { kind: "compensate" }
  >({ kind: "roster" });

  const [rosterSearch, setRosterSearch] = useState("");
  const [modalError, setModalError] = useState("");
  const [busy, setBusy] = useState("");

  // Per-subscription extend draft
  const [extendValue, setExtendValue] = useState("1");
  const [extendUnit, setExtendUnit] = useState("months");

  // Compensation modal state
  const [compStart, setCompStart] = useState(node.CompensationStart || "");
  const [compEnd, setCompEnd] = useState(node.CompensationEnd || "");
  const [compValue, setCompValue] = useState("1");
  const [compUnit, setCompUnit] = useState("days");
  const [compSearch, setCompSearch] = useState("");
  const [compSelected, setCompSelected] = useState<Record<string, boolean>>({});

  useEffect(() => {
    if (!open) {
      setSubModal({ kind: "roster" });
      setRosterSearch("");
      setModalError("");
      return;
    }
    if (subModal.kind === "user") {
      const targetKey = userAccessKey(subModal.user);
      const refreshed = (node.UserAccess || []).find((u) => userAccessKey(u) === targetKey);
      if (refreshed) {
        setSubModal({ kind: "user", user: refreshed });
      } else {
        setSubModal({ kind: "roster" });
      }
    }
  }, [open, node]);

  const users = node.UserAccess || [];
  const filteredUsers = useMemo(() => {
    const q = rosterSearch.trim().toLocaleLowerCase();
    if (!q) return users;
    return users.filter((u) => `${u.Name} ${u.PlanName || ""}`.toLocaleLowerCase().includes(q));
  }, [users, rosterSearch]);

  const finiteCandidates = useMemo(() => users.filter((u) => Boolean(u.MembershipID)), [users]);

  const openCompensate = () => {
    setCompStart(node.CompensationStart || "");
    setCompEnd(node.CompensationEnd || "");
    setCompValue("1");
    setCompUnit("days");
    setCompSearch("");
    const initial: Record<string, boolean> = {};
    for (const u of finiteCandidates) {
      initial[u.MembershipID] = Boolean(u.CompensationSelected);
    }
    setCompSelected(initial);
    setModalError("");
    setSubModal({ kind: "compensate" });
  };

  const applyCompRange = (nextStart: string, nextEnd: string) => {
    setCompStart(nextStart);
    setCompEnd(nextEnd);
    const s = parseUTC8Input(nextStart);
    const e = parseUTC8Input(nextEnd);
    const valid = Number.isFinite(s) && Number.isFinite(e) && s < e;
    const nextSel: Record<string, boolean> = {};
    for (const u of finiteCandidates) {
      const subStart = Date.parse(u.SubscriptionStartedAt || "");
      const subEnd = Date.parse(u.SubscriptionEndsAfter || "");
      nextSel[u.MembershipID] = valid && subStart < e && subEnd > s;
    }
    setCompSelected(nextSel);
  };

  const runAction = async (
    key: string,
    url: string,
    fields: Record<string, string | string[]>,
    after?: () => void,
  ) => {
    if (busy) return;
    setBusy(key);
    setModalError("");
    try {
      const res = await submitMutation(url, fields);
      after?.();
      showToast(res.notice || t("Saved."));
      await onReload();
    } catch (err) {
      setModalError(err instanceof ApiError ? err.message : t("Request failed."));
    } finally {
      setBusy("");
    }
  };

  if (!open) return null;

  if (subModal.kind === "user") {
    const u = subModal.user;
    const subID = u.PlanSubscriptionID || "";
    return (
      <Modal
        open
        onClose={() => setSubModal({ kind: "roster" })}
        eyebrow={`${node.Name} · ${u.PlanName || t("User access")}`}
        title={u.Name}
        className="user-access-dialog"
        footer={
          <>
            <Link className="button button--secondary" to={u.URL} onClick={onClose}>
              {u.System ? t("Open My Subscription") : t("Open User")}
            </Link>
            {!u.System && (
              <Link className="button button--secondary" to="/plans" onClick={onClose}>
                {t("Manage in Plans")}
              </Link>
            )}
            {!u.System && subID && (
              <ConfirmButton
                label={t("Remove plan")}
                confirmLabel={t("Confirm remove")}
                className="button button--danger"
                confirmClassName="button button--danger"
                disabled={Boolean(busy)}
                onConfirm={() =>
                  void runAction(
                    "remove-plan",
                    `/plan-subscriptions/${encodeURIComponent(subID)}/remove`,
                    { return_to: "plans" },
                    () => setSubModal({ kind: "roster" }),
                  )
                }
              />
            )}
            <button type="button" className="button button--secondary" onClick={() => setSubModal({ kind: "roster" })}>
              {t("Close")}
            </button>
          </>
        }
      >
        <div className="modal__body stack">
          {modalError && <div className="notice notice--error">{modalError}</div>}
          <dl className="membership-facts">
            {u.PlanName && (
              <div>
                <dt>{t("Plans")}</dt>
                <dd>
                  {u.PlanName}
                  {u.MultiplierLabel ? ` (${u.MultiplierLabel})` : ""}
                </dd>
              </div>
            )}
            {!u.System && (
              <div>
                <dt>{t("Shared traffic used")}</dt>
                <dd>{u.Plan.UsageLabel}</dd>
              </div>
            )}
            <div>
              <dt>{t("Monthly quota")}</dt>
              <dd>{u.Plan.QuotaLabel}</dd>
            </div>
            {!u.System && (
              <div>
                <dt>{t("Reset time")}</dt>
                <dd>
                  <LocalTime dateTime={u.Plan.ResetAt} fallback={u.Plan.ResetLabel} />
                </dd>
              </div>
            )}
            <div>
              <dt>{t("Expiration")}</dt>
              <dd>
                {u.Plan.ExpirationAt ? (
                  <LocalTime dateTime={u.Plan.ExpirationAt} fallback={u.Plan.ExpirationLabel} />
                ) : (
                  u.Plan.ExpirationLabel
                )}
              </dd>
            </div>
          </dl>

          {!u.System && subID && (
            <section className="membership-maintenance">
              <h3>{t("Access maintenance")}</h3>
              {u.Plan.CanExtend && (
                <form
                  className="membership-extension"
                  onSubmit={(e) => {
                    e.preventDefault();
                    void runAction(
                      "extend",
                      `/plan-subscriptions/${encodeURIComponent(subID)}/extend`,
                      { return_to: "plans", extension_value: extendValue, extension_unit: extendUnit },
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
                      `/plan-subscriptions/${encodeURIComponent(subID)}/traffic-reset`,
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
                      `/plan-subscriptions/${encodeURIComponent(subID)}/credential-reset`,
                      { return_to: "plans" },
                    )
                  }
                />
              </div>
            </section>
          )}
        </div>
      </Modal>
    );
  }

  if (subModal.kind === "compensate") {
    const selectedIds = Object.entries(compSelected)
      .filter(([, checked]) => checked)
      .map(([id]) => id);
    const q = compSearch.trim().toLocaleLowerCase();
    const visibleCandidates = finiteCandidates.filter(
      (c) => !q || `${c.Name} ${c.PlanName || ""}`.toLocaleLowerCase().includes(q),
    );

    return (
      <Modal
        open
        onClose={() => setSubModal({ kind: "roster" })}
        eyebrow={t("Subscription compensation")}
        title={node.Name}
        className="grant-access-dialog"
      >
        <form
          onSubmit={(e) => {
            e.preventDefault();
            if (selectedIds.length === 0) return;
            void runAction(
              "compensate",
              `/proxy-nodes/${encodeURIComponent(node.ID)}/users/compensate`,
              {
                outage_started_at: compStart,
                outage_ended_at: compEnd,
                compensation_value: compValue,
                compensation_unit: compUnit,
                membership_ids: selectedIds,
              },
              () => setSubModal({ kind: "roster" }),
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
                <span className="plan-checklist__summary">
                  <strong>
                    {selectedIds.length} {t("selected")}
                  </strong>
                  {visibleCandidates.length > 0 && (() => {
                    const allVisibleChecked = visibleCandidates.every((cand) => Boolean(compSelected[cand.MembershipID]));
                    return (
                      <button
                        type="button"
                        className="button-link checklist-select-all"
                        onClick={() =>
                          setCompSelected((prev) => {
                            const next = { ...prev };
                            for (const cand of visibleCandidates) next[cand.MembershipID] = !allVisibleChecked;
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
              {visibleCandidates.length > 0 ? (
                <div className="compensation-candidates">
                  {visibleCandidates.map((cand) => (
                    <label key={cand.MembershipID} className="compensation-candidate">
                      <input
                        type="checkbox"
                        checked={Boolean(compSelected[cand.MembershipID])}
                        onChange={(e) =>
                          setCompSelected((prev) => ({ ...prev, [cand.MembershipID]: e.target.checked }))
                        }
                      />
                      <span>
                        <strong>
                          {cand.Name}
                          {cand.PlanName ? ` · ${cand.PlanName}` : ""}
                        </strong>
                        <small>
                          {cand.Plan.StatusLabel} ·{" "}
                          {cand.Plan.ExpirationAt ? (
                            <LocalTime dateTime={cand.Plan.ExpirationAt} fallback={cand.Plan.ExpirationLabel} />
                          ) : (
                            cand.Plan.ExpirationLabel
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
            <button type="button" className="button button--secondary" onClick={() => setSubModal({ kind: "roster" })}>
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
      </Modal>
    );
  }

  // Main Users Roster Modal
  return (
    <Modal
      open
      onClose={onClose}
      eyebrow={`${node.Name} · ${t("User access")}`}
      title={t("Users")}
      className="proxy-node-users-dialog"
      footer={
        <>
          {node.FiniteMemberCount > 0 && (
            <button type="button" className="button button--secondary" onClick={openCompensate}>
              {t("Compensate")}
            </button>
          )}
          <Link className="button button--primary" to="/plans" onClick={onClose}>
            {t("Manage in Plans")}
          </Link>
          <button type="button" className="button button--secondary" onClick={onClose}>
            {t("Close")}
          </button>
        </>
      }
    >
      <div className="modal__body proxy-node-users-dialog__body">
        <section className="panel proxy-node-user-module">
          <div className="panel__header">
            <div>
              <h3>{t("Access roster")}</h3>
              <p className="form-help">{t("Access to Proxy Nodes is managed through Plans.")}</p>
            </div>
          </div>
          {users.length > 0 ? (
            <>
              <div className="module-toolbar">
                <label className="module-search">
                  <span className="sr-only">{t("Search assigned users")}</span>
                  <input
                    type="search"
                    value={rosterSearch}
                    onChange={(e) => setRosterSearch(e.target.value)}
                    placeholder={t("Search assigned users")}
                    autoComplete="off"
                  />
                  {rosterSearch && (
                    <button
                      type="button"
                      aria-label={t("Clear user search")}
                      onClick={() => setRosterSearch("")}
                    >
                      ×
                    </button>
                  )}
                </label>
                <span className="module-toolbar__result" aria-live="polite">
                  {countLabel(filteredUsers.length, "user")}
                </span>
              </div>
              {filteredUsers.length > 0 ? (
                <div className="proxy-node-user-grid">
                  {filteredUsers.map((u) => (
                    <button
                      key={userAccessKey(u)}
                      type="button"
                      className={`proxy-node-user-card ${u.System ? "proxy-node-user-card--system" : ""}`}
                      onClick={() => {
                        setExtendValue("1");
                        setExtendUnit("months");
                        setModalError("");
                        setSubModal({ kind: "user", user: u });
                      }}
                    >
                      <span className="proxy-node-user-card__avatar" aria-hidden="true">
                        {u.Initial}
                      </span>
                      <span className="proxy-node-user-card__copy">
                        <strong>
                          {u.Name}
                          {u.MultiplierLabel ? (
                            <>
                              {" "}
                              <span className="multiplier-badge">{u.MultiplierLabel}</span>
                            </>
                          ) : null}
                        </strong>
                        <small>
                          {u.System
                            ? t("System Access · Unlimited")
                            : `${u.PlanName ? `${u.PlanName} · ` : ""}${t("Used")} ${u.Plan.UsageLabel} / ${u.Plan.QuotaLabel}`}
                        </small>
                      </span>
                      <span
                        className={`membership-status membership-status--${u.System ? "reference" : u.Plan.StatusClass}`}
                      >
                        {u.System ? t("Protected") : u.Plan.StatusLabel}
                      </span>
                      <span className="proxy-node-user-card__arrow" aria-hidden="true">
                        ›
                      </span>
                    </button>
                  ))}
                </div>
              ) : (
                <div className="panel__empty">
                  <p>{t("No assigned users match this search.")}</p>
                </div>
              )}
            </>
          ) : (
            <div className="panel__empty panel__empty--action">
              <strong>{t("No users assigned")}</strong>
              <Link className="button button--primary" to="/plans" onClick={onClose}>
                {t("Manage in Plans")}
              </Link>
            </div>
          )}
        </section>
      </div>
    </Modal>
  );
};
