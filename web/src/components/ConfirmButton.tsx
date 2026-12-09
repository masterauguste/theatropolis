import React, { useEffect, useState } from "react";
import { useApp } from "../context/AppContext";

interface ConfirmButtonProps {
  label: string;
  confirmLabel?: string;
  cancelLabel?: string;
  onConfirm: () => void | Promise<void>;
  className?: string;
  confirmClassName?: string;
  disabled?: boolean;
  busy?: boolean;
  busyLabel?: string;
  timeoutMs?: number;
}

export const ConfirmButton: React.FC<ConfirmButtonProps> = ({
  label,
  confirmLabel,
  cancelLabel,
  onConfirm,
  className = "button-link button-link--danger",
  confirmClassName = "button button--danger button--small",
  disabled = false,
  busy = false,
  busyLabel,
  timeoutMs = 4500,
}) => {
  const { t } = useApp();
  const [armed, setArmed] = useState(false);

  useEffect(() => {
    if (!armed) return;
    const timer = window.setTimeout(() => setArmed(false), timeoutMs);
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.stopPropagation();
        setArmed(false);
      }
    };
    window.addEventListener("keydown", onKeyDown, true);
    return () => {
      window.clearTimeout(timer);
      window.removeEventListener("keydown", onKeyDown, true);
    };
  }, [armed, timeoutMs]);

  useEffect(() => {
    if (disabled || busy) setArmed(false);
  }, [disabled, busy]);

  if (!armed) {
    return (
      <button
        type="button"
        className={className}
        disabled={disabled || busy}
        onClick={() => setArmed(true)}
      >
        {busy && busyLabel ? busyLabel : label}
      </button>
    );
  }

  return (
    <span className="confirm-button-group" role="group" aria-label={label}>
      <button
        type="button"
        className={confirmClassName}
        disabled={disabled || busy}
        onClick={() => {
          setArmed(false);
          void onConfirm();
        }}
      >
        {confirmLabel || t("Confirm delete")}
      </button>
      <button
        type="button"
        className="button button--secondary button--small"
        disabled={busy}
        onClick={() => setArmed(false)}
      >
        {cancelLabel || t("Cancel")}
      </button>
    </span>
  );
};
