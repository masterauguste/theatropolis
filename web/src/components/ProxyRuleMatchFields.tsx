import React, { useCallback, useEffect, useState } from "react";
import { fetchRuleSetCatalog } from "../api/client";
import { useApp } from "../context/AppContext";
import { SelectBox, type SelectOption } from "./SelectBox";

const PROTOCOL_OPTIONS: SelectOption[] = [
  { value: "http", label: "HTTP", detail: "TCP" },
  { value: "tls", label: "TLS", detail: "TCP" },
  { value: "quic", label: "QUIC", detail: "UDP" },
  { value: "bittorrent", label: "BitTorrent", detail: "TCP / UDP" },
  { value: "dns", label: "DNS", detail: "TCP / UDP" },
  { value: "stun", label: "STUN", detail: "UDP" },
  { value: "dtls", label: "DTLS", detail: "UDP" },
  { value: "ssh", label: "SSH", detail: "TCP" },
  { value: "rdp", label: "RDP", detail: "TCP" },
  { value: "ntp", label: "NTP", detail: "UDP" },
];

const NETWORK_OPTIONS: SelectOption[] = [
  { value: "tcp", label: "TCP" },
  { value: "udp", label: "UDP" },
];

interface ProxyRuleMatchFieldsProps {
  match: string;
  values: string;
  onMatchChange: (match: string) => void;
  onValuesChange: (values: string) => void;
  allowAllFallback?: boolean;
  includeLegacyRuleSet?: boolean;
}

export const ProxyRuleMatchFields: React.FC<ProxyRuleMatchFieldsProps> = ({
  match,
  values,
  onMatchChange,
  onValuesChange,
  allowAllFallback = true,
  includeLegacyRuleSet = false,
}) => {
  const { t } = useApp();
  const kind = match === "geosite" || match === "geoip" ? match : "";
  const isStaticSelect = match === "protocol" || match === "network";
  const [catalogOptions, setCatalogOptions] = useState<string[]>([]);
  const [catalogLoading, setCatalogLoading] = useState(false);
  const [catalogError, setCatalogError] = useState("");

  const loadCatalog = useCallback(async (targetKind: "geosite" | "geoip") => {
    setCatalogLoading(true);
    setCatalogError("");
    try {
      const opts = await fetchRuleSetCatalog(targetKind);
      setCatalogOptions(opts);
    } catch {
      setCatalogError(t("Rule set catalog unavailable."));
    } finally {
      setCatalogLoading(false);
    }
  }, [t]);

  useEffect(() => {
    if (kind === "geosite" || kind === "geoip") {
      void loadCatalog(kind);
    }
  }, [kind, loadCatalog]);

  const matchOptions = [
    ...(includeLegacyRuleSet || match === "rule_set"
      ? [{ value: "rule_set", label: t("Legacy custom rule — choose a supported match") }]
      : []),
    ...(allowAllFallback ? [{ value: "none", label: t("All Traffic") }] : []),
    { value: "protocol", label: t("Protocol") },
    { value: "domain", label: t("Domain") },
    { value: "domain_suffix", label: t("Domain suffix") },
    { value: "domain_keyword", label: t("Domain keyword") },
    { value: "domain_regex", label: t("Domain regex") },
    { value: "ip_cidr", label: t("IP / CIDR") },
    { value: "geosite", label: "Geosite" },
    { value: "geoip", label: "GeoIP" },
    { value: "network", label: t("Transport Protocol") },
  ];

  const ruleSetSelectOptions = (() => {
    const items: SelectOption[] = [
      {
        value: "",
        label: kind === "geosite" ? t("Select a Geosite rule set") : t("Select a GeoIP rule set"),
        disabled: true,
      },
    ];
    if (values && !catalogOptions.includes(values)) {
      items.push({ value: values, label: values.replaceAll("\n", ", ") });
    }
    for (const opt of catalogOptions) {
      items.push({ value: opt, label: opt });
    }
    return items;
  })();

  const normalizedStaticValue = isStaticSelect ? values.trim().toLowerCase() : values;
  const staticBaseOptions = match === "protocol" ? PROTOCOL_OPTIONS : NETWORK_OPTIONS;
  const staticSelectValue =
    isStaticSelect && staticBaseOptions.some((opt) => opt.value === normalizedStaticValue)
      ? normalizedStaticValue
      : values;

  const staticSelectOptions = (() => {
    const items: SelectOption[] = [
      {
        value: "",
        label: match === "protocol" ? t("Select a protocol") : t("Select a transport protocol"),
        disabled: true,
      },
    ];
    if (staticSelectValue && !staticBaseOptions.some((opt) => opt.value === staticSelectValue)) {
      items.push({ value: staticSelectValue, label: staticSelectValue.replaceAll("\n", ", ") });
    }
    for (const opt of staticBaseOptions) {
      items.push(opt);
    }
    return items;
  })();

  return (
    <>
      <label className="field">
        <span>{t("Match type")}</span>
        <SelectBox
          searchable={false}
          value={match}
          onChange={(nextMatch) => {
            const nextKind = nextMatch === "geosite" || nextMatch === "geoip" ? nextMatch : "";
            onMatchChange(nextMatch);
            if (nextMatch === "none" || (nextKind && nextKind !== kind)) {
              onValuesChange("");
              return;
            }
            if (nextMatch === "protocol") {
              const normalized = values.trim().toLowerCase();
              onValuesChange(PROTOCOL_OPTIONS.some((opt) => opt.value === normalized) ? normalized : "");
              return;
            }
            if (nextMatch === "network") {
              const normalized = values.trim().toLowerCase();
              onValuesChange(NETWORK_OPTIONS.some((opt) => opt.value === normalized) ? normalized : "");
              return;
            }
            if (isStaticSelect || kind) {
              onValuesChange("");
            }
          }}
          options={matchOptions}
        />
      </label>

      {match !== "none" && !kind && !isStaticSelect && (
        <label className="field">
          <span>{t("Value")}</span>
          <input
            type="text"
            data-route-field="match_values"
            placeholder={
              match === "domain"
                ? "example.com"
                : match === "domain_suffix"
                  ? "openai.com"
                  : match === "domain_keyword"
                    ? "google"
                    : match === "domain_regex"
                      ? "^.*\\.example\\.com$"
                      : match === "ip_cidr"
                        ? "10.0.0.0/8"
                        : t("Single match value")
            }
            value={values}
            onChange={(e) => onValuesChange(e.target.value)}
            required
          />
          <small>{t("Enter a single value per branch.")}</small>
        </label>
      )}

      {isStaticSelect && (
        <label className="field">
          <span>{match === "protocol" ? t("Protocol") : t("Transport Protocol")}</span>
          <SelectBox
            searchable
            value={staticSelectValue}
            onChange={onValuesChange}
            options={staticSelectOptions}
          />
        </label>
      )}

      {kind && (
        <label className="field">
          <span>{kind === "geosite" ? "Geosite" : "GeoIP"}</span>
          <SelectBox
            searchable
            value={values}
            onChange={onValuesChange}
            options={ruleSetSelectOptions}
            disabled={catalogLoading && !values}
            placeholder={catalogLoading ? t("Loading…") : undefined}
          />
          {catalogLoading && <small className="subscription-geosite-status">{t("Loading…")}</small>}
          {catalogError && (
            <small className="subscription-geosite-status">
              <span>{catalogError}</span>{" "}
              <button
                type="button"
                className="button-link"
                onClick={() => void loadCatalog(kind)}
              >
                {t("Retry")}
              </button>
            </small>
          )}
        </label>
      )}
    </>
  );
};
