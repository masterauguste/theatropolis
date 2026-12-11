import React, { useRef, useState } from "react";
import type { LinkLatencyView, ProxyTreeBranchView, ProxyTreeHopView, ProxyTreeRouteView } from "../api/types";
import { useApp } from "../context/AppContext";
import { computeDropIndex, isNoOpSameListDrop, reorderList, type DragDirection } from "../utils/dragSort";

interface ProxyTreeProps {
  hop: ProxyTreeHopView;
  latencies: Record<string, LinkLatencyView>;
  locked: boolean;
  onOpenEntrance: () => void;
  onOpenInspector: (inspectorId: string) => void;
  onAddBranch: (hop: ProxyTreeHopView) => void;
  onReorderHopRules: (hopId: string, allRuleIds: string, visibleRuleIds: string[]) => Promise<void>;
}

interface BranchDragState {
  ruleId: string;
  sourceIdx: number;
  label: string;
  values: string;
  x: number;
  y: number;
  width: number;
  targetIdx: number;
}

const LatencyBadge: React.FC<{ linkId: string; initial: LinkLatencyView; live?: LinkLatencyView }> = ({
  initial,
  live,
}) => {
  const { t } = useApp();
  const sample = live || initial;
  const status = sample?.status || "pending";
  const label =
    status === "unreachable" ? t("Unavailable") : status === "stale" ? t("Stale") : sample?.label || "—";
  return (
    <span className={`link-latency link-latency--${status}`}>
      <span aria-hidden="true" />
      <b>{label}</b>
    </span>
  );
};

const TerminalOutcome: React.FC<{ route: ProxyTreeRouteView; onOpenInspector: (id: string) => void }> = ({
  route,
  onOpenInspector,
}) => {
  const { t } = useApp();
  return (
    <div className="proxy-map__outcome">
      <div className={`proxy-map__route-label ${route.Uncertain ? "proxy-map__route-label--runtime" : ""}`}>
        <span className="proxy-map__condition">
          <b>{route.Label}</b>
          {(route.Match || route.Values) && (
            <span>
              {route.Match}
              {route.Values ? ` · ${route.Values}` : ""}
            </span>
          )}
        </span>
        {route.Uncertain && (
          <span
            className="proxy-map__runtime"
            title={t("Reachability depends on runtime DNS or Rule Set data")}
            aria-label={t("Runtime-dependent path")}
          >
            ?
          </span>
        )}
      </div>
      <button
        type="button"
        className={`proxy-map__node proxy-map__node--terminal proxy-map__node--${route.TargetKind}`}
        onClick={() => onOpenInspector(route.InspectorID)}
        aria-label={`${route.TargetLabel} · ${t("Exit")}`}
      >
        <span className="proxy-map__node-mark" aria-hidden="true">
          {route.TargetKind === "direct" ? (
            <svg viewBox="0 0 20 20">
              <path d="M6 14 14 6M8 6h6v6" />
            </svg>
          ) : (
            <svg viewBox="0 0 20 20">
              <circle cx="10" cy="10" r="6.5" />
              <path d="m5.5 5.5 9 9" />
            </svg>
          )}
        </span>
        <span className="proxy-map__node-copy">
          <strong>{route.TargetLabel}</strong>
          <small>{t("Exit")}</small>
        </span>
      </button>
    </div>
  );
};

export const ProxyTree: React.FC<ProxyTreeProps> = ({
  hop,
  latencies,
  locked,
  onOpenEntrance,
  onOpenInspector,
  onAddBranch,
  onReorderHopRules,
}) => {
  const { t } = useApp();
  const branches = hop.Branches || [];
  const conditional = branches.filter((b) => !b.Fallback);
  const fallbacks = branches.filter((b) => b.Fallback);
  const draggableRules = conditional.filter((b) => Boolean(b.RuleID));

  const outcomesRef = useRef<HTMLDivElement>(null);
  const suppressClickRef = useRef(false);
  const [dragState, setDragState] = useState<BranchDragState | null>(null);

  const handleBranchPointerDown = (
    branch: ProxyTreeBranchView,
    ruleIdx: number,
    e: React.PointerEvent<HTMLButtonElement>,
  ) => {
    if (e.button !== 0 || locked || !branch.RuleID || draggableRules.length < 2) return;
    const buttonEl = e.currentTarget;
    const rect = buttonEl.getBoundingClientRect();
    const startX = e.clientX;
    const startY = e.clientY;
    const offsetX = startX - rect.left;
    const offsetY = startY - rect.top;

    let active = false;
    let lastY = startY;
    let direction: DragDirection = "none";
    let currentTargetIdx = ruleIdx;

    const measureTarget = (clientY: number, dir: DragDirection): number => {
      const container = outcomesRef.current;
      if (!container) return ruleIdx;
      const items = Array.from(container.children).filter((el): el is HTMLElement =>
        el.hasAttribute("data-hop-rule-item"),
      );
      const rects = items.map((el) => {
        const r = el.getBoundingClientRect();
        return { top: r.top, height: r.height };
      });
      return computeDropIndex(rects, clientY, dir);
    };

    const cleanup = () => {
      window.removeEventListener("pointermove", onMove);
      window.removeEventListener("pointerup", onUp);
      window.removeEventListener("pointercancel", onCancel);
      window.removeEventListener("keydown", onKeyDown, true);
      document.body.classList.remove("is-pointer-dragging");
      setDragState(null);
    };

    const onMove = (ev: PointerEvent) => {
      if (!active) {
        if (Math.hypot(ev.clientX - startX, ev.clientY - startY) < 6) return;
        active = true;
        document.body.classList.add("is-pointer-dragging");
      }
      ev.preventDefault();
      const dy = ev.clientY - lastY;
      if (Math.abs(dy) >= 1) {
        direction = dy > 0 ? "down" : "up";
        lastY = ev.clientY;
      }
      currentTargetIdx = measureTarget(ev.clientY, direction);
      setDragState({
        ruleId: branch.RuleID,
        sourceIdx: ruleIdx,
        label: branch.RuleLabel,
        values: branch.RuleValues || "",
        x: ev.clientX - offsetX,
        y: ev.clientY - offsetY,
        width: rect.width,
        targetIdx: currentTargetIdx,
      });
    };

    const onUp = () => {
      const wasActive = active;
      const finalTargetIdx = currentTargetIdx;
      cleanup();
      if (!wasActive) return;
      suppressClickRef.current = true;
      window.setTimeout(() => {
        suppressClickRef.current = false;
      }, 60);
      const currentOrder = draggableRules.map((b) => b.RuleID);
      const res = reorderList(currentOrder, ruleIdx, finalTargetIdx);
      if (res.changed) {
        void onReorderHopRules(hop.ID, hop.AllRuleIDs, res.list);
      }
    };

    const onCancel = () => {
      cleanup();
    };

    const onKeyDown = (ev: KeyboardEvent) => {
      if (ev.key === "Escape") {
        ev.preventDefault();
        cleanup();
      }
    };

    window.addEventListener("pointermove", onMove, { passive: false });
    window.addEventListener("pointerup", onUp);
    window.addEventListener("pointercancel", onCancel);
    window.addEventListener("keydown", onKeyDown, true);
  };

  const visibleDropIdx =
    dragState && !isNoOpSameListDrop(dragState.sourceIdx, dragState.targetIdx) ? dragState.targetIdx : -1;

  const renderBranch = (branch: ProxyTreeBranchView, idx: number, ruleIdx: number) => {
    const inspectorId = branch.Block
      ? branch.InspectorID
      : branch.RuleID
        ? `rule-${branch.RuleID}`
        : `link-${branch.LinkID}`;
    const canDrag = ruleIdx >= 0 && !locked && draggableRules.length > 1;
    const isDraggingThis = Boolean(dragState && branch.RuleID && dragState.ruleId === branch.RuleID);
    const showDropBefore = ruleIdx >= 0 && visibleDropIdx === ruleIdx;
    const showDropAfter = ruleIdx >= 0 && ruleIdx === draggableRules.length - 1 && visibleDropIdx === draggableRules.length;

    return (
      <div
        key={`${branch.LinkID}-${branch.RuleID || idx}`}
        data-hop-rule-item={ruleIdx >= 0 ? branch.RuleID : undefined}
        className={`proxy-map__outcome ${isDraggingThis ? "is-dragging" : ""}`.trim()}
      >
        {showDropBefore && <span className="proxy-map__drop-line proxy-map__drop-line--before" aria-hidden="true" />}
        {showDropAfter && <span className="proxy-map__drop-line proxy-map__drop-line--after" aria-hidden="true" />}
        <button
          type="button"
          className={[
            "proxy-map__link",
            !branch.Block && branch.LinkID ? "proxy-map__link--with-latency" : "",
            !branch.Used ? "proxy-map__link--unused" : "",
            branch.Fallback ? "proxy-map__link--fallback" : "",
            branch.Uncertain ? "proxy-map__link--runtime" : "",
            canDrag ? "proxy-map__link--draggable" : "",
          ]
            .filter(Boolean)
            .join(" ")}
          onPointerDown={(e) => {
            if (canDrag) handleBranchPointerDown(branch, ruleIdx, e);
          }}
          onClick={() => {
            if (suppressClickRef.current) return;
            onOpenInspector(inspectorId);
          }}
        >
          {branch.RuleID && (
            <span className="proxy-map__drag-handle" aria-hidden="true" title={t("Drag to change priority")}>
              ⋮⋮
            </span>
          )}
          <span className="proxy-map__condition">
            <span className="proxy-map__condition-head">
              <b>{branch.RuleLabel}</b>
              {!branch.Block && branch.LinkID && (
                <LatencyBadge linkId={branch.LinkID} initial={branch.Latency} live={latencies[branch.LinkID]} />
              )}
            </span>
            {branch.RuleValues && (
              <span className="proxy-map__condition-val" title={branch.RuleValues}>
                {branch.RuleValues}
              </span>
            )}
          </span>
          {branch.Uncertain && (
            <span
              className="proxy-map__runtime"
              title={t("Reachability depends on runtime DNS or Rule Set data")}
              aria-hidden="true"
            >
              ?
            </span>
          )}
        </button>

        {branch.Block ? (() => {
          const isDirect = branch.Action === "direct";
          return (
            <button
              type="button"
              className={`proxy-map__node proxy-map__node--terminal ${isDirect ? "proxy-map__node--direct" : "proxy-map__node--reject"}`}
              onClick={() => onOpenInspector(branch.InspectorID)}
              aria-label={`${isDirect ? t("Direct") : t("Reject")} · ${t("Rule")}`}
            >
              <span className="proxy-map__node-mark" aria-hidden="true">
                {isDirect ? (
                  <svg viewBox="0 0 20 20">
                    <path d="M6 14 14 6M8 6h6v6" />
                  </svg>
                ) : (
                  <svg viewBox="0 0 20 20">
                    <circle cx="10" cy="10" r="6.5" />
                    <path d="m5.5 5.5 9 9" />
                  </svg>
                )}
              </span>
              <span className="proxy-map__node-copy">
                <strong>{isDirect ? t("Direct") : t("Reject")}</strong>
                <small>{t("Rule")}</small>
              </span>
            </button>
          );
        })() : branch.Child ? (
          <ProxyTree
            hop={branch.Child}
            latencies={latencies}
            locked={locked}
            onOpenEntrance={onOpenEntrance}
            onOpenInspector={onOpenInspector}
            onAddBranch={onAddBranch}
            onReorderHopRules={onReorderHopRules}
          />
        ) : null}
      </div>
    );
  };

  const showOutcomes = branches.length > 0 || (hop.ShowFallback && hop.Fallback?.TargetKind === "reject");

  let ruleCursor = 0;

  return (
    <article className="proxy-map__subtree">
      <div className="proxy-map__hop-anchor">
        <button
          type="button"
          className={`proxy-map__node proxy-map__node--hop ${hop.IsEntrance ? "proxy-map__node--entrance" : ""}`}
          onClick={() => (hop.IsEntrance ? onOpenEntrance() : onOpenInspector(`hop-${hop.ID}`))}
        >
          <span className="proxy-map__node-mark" aria-hidden="true">
            {hop.IsEntrance ? (
              <svg viewBox="0 0 20 20">
                <path d="M3.5 10h8.5m0 0-3-3m3 3-3 3" />
                <path d="M12.5 5.2a5.5 5.5 0 1 1 0 9.6" />
              </svg>
            ) : (
              <svg viewBox="0 0 20 20">
                <rect x="4" y="4.5" width="12" height="4.5" rx="1.4" />
                <rect x="4" y="11" width="12" height="4.5" rx="1.4" />
                <circle cx="7" cy="6.75" r=".75" fill="currentColor" stroke="none" />
                <circle cx="7" cy="13.25" r=".75" fill="currentColor" stroke="none" />
              </svg>
            )}
          </span>
          <span className="proxy-map__node-copy">
            <strong>{hop.Name}</strong>
            <small>{hop.IsEntrance ? t("Entrance") : t("Hop")}</small>
          </span>
          {hop.Deleted ? (
            <span className="proxy-map__node-status proxy-map__node-status--deleted">
              {hop.IsEntrance ? t("Entrance Server Deleted") : t("Relay Server Deleted")}
            </span>
          ) : hop.Offline ? (
            <span className={`proxy-map__node-status proxy-map__node-status--${hop.IsEntrance ? "entrance" : "relay"}`}>
              {hop.IsEntrance ? t("Entrance Offline") : t("Relay Offline")}
            </span>
          ) : null}
        </button>
        <div className="proxy-map__add-branch-wrap">
          <button
            type="button"
            className="proxy-map__add-branch"
            disabled={locked}
            aria-label={`${t("Create Branch")} — ${hop.Name}`}
            onClick={() => onAddBranch(hop)}
          >
            <svg viewBox="0 0 16 16" aria-hidden="true">
              <path d="M8 3.25v9.5M3.25 8h9.5" />
            </svg>
            <span>{t("Create Branch")}</span>
          </button>
        </div>
      </div>

      {showOutcomes && (
        <div className="proxy-map__outcomes" ref={outcomesRef}>
          {conditional.map((b, i) => {
            const ruleIdx = b.RuleID ? ruleCursor++ : -1;
            return renderBranch(b, i, ruleIdx);
          })}
          {fallbacks.map((b, i) => renderBranch(b, i, -1))}
          {hop.ShowFallback && (branches.length > 0 || hop.Fallback?.TargetKind === "reject") && (
            <TerminalOutcome route={hop.Fallback} onOpenInspector={onOpenInspector} />
          )}
        </div>
      )}

      {dragState && (
        <div
          className="proxy-map__drag-ghost"
          aria-hidden="true"
          style={{
            left: `${dragState.x}px`,
            top: `${dragState.y}px`,
            width: `${dragState.width}px`,
          }}
        >
          <span className="proxy-map__drag-handle">⋮⋮</span>
          <span className="proxy-map__condition">
            <b>{dragState.label}</b>
            {dragState.values && <span>{dragState.values}</span>}
          </span>
        </div>
      )}
    </article>
  );
};
