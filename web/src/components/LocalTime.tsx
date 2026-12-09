import React, { useMemo } from "react";
import { useApp } from "../context/AppContext";

interface LocalTimeProps {
  dateTime: string;
  fallback?: string;
}

export function parseTimestamp(raw: string): Date | null {
  const trimmed = (raw || "").trim();
  if (!trimmed) return null;

  // ISO-like YYYY-MM-DD HH:MM(:SS)? (UTC+8)
  const isoSpace = trimmed.match(
    /^(\d{4})-(\d{2})-(\d{2})[ T](\d{2}):(\d{2})(?::(\d{2}))?\s*(?:\(?UTC([+-]\d{1,2})\)?)?$/,
  );
  if (isoSpace) {
    const [, y, m, d, hh, mm, ss = "00", tz] = isoSpace;
    const offset = tz
      ? `${tz[0]}${tz.slice(1).padStart(2, "0")}:00`
      : "Z";
    const parsed = new Date(`${y}-${m}-${d}T${hh}:${mm}:${ss}${offset}`);
    if (!Number.isNaN(parsed.getTime())) return parsed;
  }

  // Localized Chinese date: 2026年12月9日 04:30(:05)? (UTC+8)
  const zhMatch = trimmed.match(
    /^(\d{4})年(\d{1,2})月(\d{1,2})日\s+(\d{1,2}):(\d{2})(?::(\d{2}))?\s*(?:\(?UTC([+-]\d{1,2})\)?)?$/,
  );
  if (zhMatch) {
    const [, y, m, d, hh, mm, ss = "00", tz] = zhMatch;
    const offset = tz
      ? `${tz[0]}${tz.slice(1).padStart(2, "0")}:00`
      : "+08:00";
    const parsed = new Date(
      `${y}-${m.padStart(2, "0")}-${d.padStart(2, "0")}T${hh.padStart(2, "0")}:${mm}:${ss}${offset}`,
    );
    if (!Number.isNaN(parsed.getTime())) return parsed;
  }

  // English dates with "(UTC+8)" or "UTC+8" suffix, e.g. "2 Jan 2006, 15:04:05 UTC+8" or "Jan 2, 2006 15:04 (UTC+8)"
  const normalized = trimmed.replace(/\(?UTC([+-])(\d{1,2})\)?$/, (_, sign: string, hrs: string) => {
    return `${sign}${hrs.padStart(2, "0")}00`;
  });
  const direct = new Date(normalized);
  if (!Number.isNaN(direct.getTime())) return direct;

  return null;
}

export const LocalTime: React.FC<LocalTimeProps> = ({ dateTime, fallback }) => {
  const { locale } = useApp();
  const formatted = useMemo(() => {
    const parsed = parseTimestamp(dateTime);
    if (!parsed) return fallback || dateTime;
    try {
      return new Intl.DateTimeFormat(locale, {
        year: "numeric",
        month: "long",
        day: "numeric",
        hour: "2-digit",
        minute: "2-digit",
        hourCycle: "h23",
      }).format(parsed);
    } catch {
      return fallback || dateTime;
    }
  }, [dateTime, fallback, locale]);

  return <time dateTime={dateTime}>{formatted}</time>;
};
