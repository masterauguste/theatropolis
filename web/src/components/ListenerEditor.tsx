import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { fetchJSON } from "../api/client";
import type {
  EndpointView,
  HostListeningSocketView,
  HostPortsResponseView,
  ListenerOptionView,
  PeeringProbePairView,
  PeeringProbeResponseView,
} from "../api/types";
import { useApp } from "../context/AppContext";
import { SelectBox, type SelectOption } from "./SelectBox";

export interface EndpointDraft {
  protocol: string;
  listen: string;
  listen_v4: string;
  listen_v6: string;
  source_address: string;
  listen_port: string;
  family: string;
  method: string;
  mux_enabled: string;
  mux_padding: string;
  mux_brutal: string;
  mux_brutal_up_mbps: string;
  mux_brutal_down_mbps: string;
  tls_mode: string;
  server_name: string;
  email: string;
  certificate_path: string;
  key_path: string;
  up_mbps: string;
  down_mbps: string;
  obfs_type: string;
}

export function endpointToDraft(ep?: EndpointView | null): EndpointDraft {
  return {
    protocol: ep?.Protocol || "anytls",
    listen: ep?.Listen || "::",
    listen_v4: ep?.ListenV4 || "",
    listen_v6: ep?.ListenV6 || "",
    source_address: ep?.SourceAddress || "",
    listen_port: ep?.ListenPort ? String(ep.ListenPort) : "443",
    family: ep?.Family || "auto",
    method: ep?.Method || "2022-blake3-aes-128-gcm",
    mux_enabled: ep?.MuxEnabled ? "1" : "0",
    mux_padding: ep?.MuxPadding ? "1" : "0",
    mux_brutal: ep?.MuxBrutal ? "1" : "0",
    mux_brutal_up_mbps: ep?.MuxBrutalUpMbps ? String(ep.MuxBrutalUpMbps) : "",
    mux_brutal_down_mbps: ep?.MuxBrutalDownMbps ? String(ep.MuxBrutalDownMbps) : "",
    tls_mode: ep?.TLSMode || "self_signed",
    server_name: ep?.ServerName || "",
    email: ep?.Email || "",
    certificate_path: ep?.CertificatePath || "",
    key_path: ep?.KeyPath || "",
    up_mbps: ep?.UpMbps ? String(ep.UpMbps) : "",
    down_mbps: ep?.DownMbps ? String(ep.DownMbps) : "",
    obfs_type: ep?.ObfsType || "",
  };
}

export function endpointDraftToFields(d: EndpointDraft, includeSource = false): Record<string, string> {
  const fields: Record<string, string> = {
    protocol: d.protocol,
    listen: d.listen,
    listen_v4: d.listen_v4,
    listen_v6: d.listen_v6,
    listen_port: d.listen_port,
    family: d.family,
    method: d.method,
    mux_enabled: d.mux_enabled,
    mux_padding: d.mux_padding,
    mux_brutal: d.mux_brutal,
    mux_brutal_up_mbps: d.mux_brutal_up_mbps,
    mux_brutal_down_mbps: d.mux_brutal_down_mbps,
    tls_mode: d.tls_mode,
    server_name: d.server_name,
    email: d.email,
    certificate_path: d.certificate_path,
    key_path: d.key_path,
    up_mbps: d.up_mbps,
    down_mbps: d.down_mbps,
    obfs_type: d.obfs_type,
  };
  if (includeSource) {
    fields.source_address = d.source_address;
  }
  return fields;
}

function compatibilityFields(protocol: string): string[] {
  const fields = ["protocol", "listen", "listenV4", "listenV6", "port"];
  if (protocol === "reverse_wireguard") return fields;
  if (protocol === "shadowsocks") {
    return [...fields, "method", "muxPadding", "muxBrutal", "muxBrutalUp", "muxBrutalDown"];
  }
  if (protocol === "smart") {
    return [...fields, "method", "tlsMode", "serverName", "email", "certificatePath", "keyPath"];
  }
  fields.push("tlsMode", "serverName", "email", "certificatePath", "keyPath");
  if (protocol === "hysteria2") fields.push("upMbps", "downMbps", "obfsType");
  return fields;
}

function boundAddresses(listen: string, listenV4: string, listenV6: string): string[] {
  const v4 = listenV4.trim();
  const v6 = listenV6.trim();
  if (v4 || v6) {
    const out: string[] = [];
    if (v4) out.push(v4);
    if (v6) out.push(v6);
    return out;
  }
  return [listen.trim() || "::"];
}

function isIPv4Literal(addr: string): boolean {
  return /^\d{1,3}(\.\d{1,3}){3}$/.test(addr);
}

function addressesOverlap(a: string, b: string): boolean {
  if (a === b || a === "::" || b === "::") return true;
  if (a === "0.0.0.0" && isIPv4Literal(b)) return true;
  if (b === "0.0.0.0" && isIPv4Literal(a)) return true;
  return false;
}

function listenerNetworks(protocol: string): string[] {
  return protocol === "shadowsocks" || protocol === "smart"
    ? ["TCP", "UDP"]
    : protocol === "hysteria2" || protocol === "reverse_wireguard"
      ? ["UDP"]
      : ["TCP"];
}

function listenersOverlap(
  a: { protocol: string; listen: string; listenV4: string; listenV6: string; port: number },
  b: { protocol: string; listen: string; listenV4: string; listenV6: string; port: number },
): boolean {
  if (a.port !== b.port) return false;
  const netsA = listenerNetworks(a.protocol);
  const netsB = listenerNetworks(b.protocol);
  if (!netsA.some((n) => netsB.includes(n))) return false;
  const addrsA = boundAddresses(a.listen, a.listenV4, a.listenV6);
  const addrsB = boundAddresses(b.listen, b.listenV4, b.listenV6);
  return addrsA.some((x) => addrsB.some((y) => addressesOverlap(x, y)));
}

export function findHostPortConflict(
  candidate: { protocol: string; listen: string; listenV4: string; listenV6: string; port: number },
  hostSockets: readonly HostListeningSocketView[],
  interfaceBindings?: Record<string, string> | null,
): HostListeningSocketView | null {
  if (!candidate.port || hostSockets.length === 0) return null;
  const nets = listenerNetworks(candidate.protocol).map((n) => n.toLowerCase());
  const rawAddrs =
    candidate.protocol === "reverse_wireguard"
      ? ["::"]
      : boundAddresses(candidate.listen, candidate.listenV4, candidate.listenV6);
  const targetAddrs = rawAddrs.map((addr) => interfaceBindings?.[addr] || addr);
  for (const sock of hostSockets) {
    if (sock.managed) continue;
    if (sock.port !== candidate.port) continue;
    if (!nets.includes(sock.network.toLowerCase())) continue;
    if (targetAddrs.some((target) => addressesOverlap(target, sock.address))) {
      return sock;
    }
  }
  return null;
}

export function suggestFreePort(
  ownerAgent: string,
  protocol: string,
  listen: string,
  catalog: readonly ListenerOptionView[],
  currentListenerId = "",
  currentPort = 0,
  listenV4 = "",
  listenV6 = "",
  hostSockets: readonly HostListeningSocketView[] = [],
  interfaceBindings?: Record<string, string> | null,
): number {
  const others = catalog.filter((preset) => preset.AgentID === ownerAgent && preset.ID !== currentListenerId);
  const isAvailable = (port: number): boolean => {
    if (port < 1024 || port > 65535 || port === 80 || port === 20045 || port === currentPort) return false;
    const cand = { protocol, listen: listen || "::", listenV4, listenV6, port };
    if (findHostPortConflict(cand, hostSockets, interfaceBindings)) return false;
    return !others.some(
      (preset) =>
        listenersOverlap(cand, {
          protocol: preset.Protocol,
          listen: preset.Listen,
          listenV4: preset.ListenV4 || "",
          listenV6: preset.ListenV6 || "",
          port: preset.ListenPort,
        }) ||
        (port === preset.ListenPort &&
          (protocol === "reverse_wireguard" || preset.Protocol === "reverse_wireguard") &&
          protocol !== "anytls" &&
          preset.Protocol !== "anytls"),
    );
  };

  const min = protocol === "reverse_wireguard" ? 51820 : 10000;
  const max = protocol === "reverse_wireguard" ? 60000 : 59999;
  for (let i = 0; i < 64; i++) {
    const candidate = min + Math.floor(Math.random() * (max - min + 1));
    if (isAvailable(candidate)) return candidate;
  }
  for (let port = min; port <= max; port++) {
    if (isAvailable(port)) return port;
  }
  return protocol === "reverse_wireguard" ? 51820 : 443;
}

function normalizeCandidate(d: EndpointDraft) {
  const tlsMode = d.tls_mode;
  const listenV4 = d.listen_v4.trim();
  const listenV6 = d.listen_v6.trim();
  return {
    protocol: d.protocol,
    listen: listenV4 || listenV6 ? "::" : d.listen.trim(),
    listenV4,
    listenV6,
    port: Number(d.listen_port || 0),
    method: d.method,
    muxPadding: d.mux_padding === "1",
    muxBrutal: d.mux_brutal === "1",
    muxBrutalUp: Number(d.mux_brutal_up_mbps || 0),
    muxBrutalDown: Number(d.mux_brutal_down_mbps || 0),
    tlsMode,
    serverName: d.server_name.trim(),
    email: tlsMode === "acme" ? d.email.trim() : "",
    certificatePath: tlsMode === "files" ? d.certificate_path.trim() : "",
    keyPath: tlsMode === "files" ? d.key_path.trim() : "",
    upMbps: Number(d.up_mbps || 0),
    downMbps: Number(d.down_mbps || 0),
    obfsType: d.obfs_type,
  };
}

function listenerToNormalized(item: ListenerOptionView) {
  return {
    protocol: item.Protocol,
    listen: item.Listen,
    listenV4: item.ListenV4 || "",
    listenV6: item.ListenV6 || "",
    port: item.ListenPort,
    method: item.Method,
    muxPadding: item.MuxPadding,
    muxBrutal: item.MuxBrutal,
    muxBrutalUp: item.MuxBrutalUp,
    muxBrutalDown: item.MuxBrutalDown,
    tlsMode: item.TLSMode,
    serverName: item.ServerName,
    email: item.TLSMode === "acme" ? item.Email : "",
    certificatePath: item.TLSMode === "files" ? item.CertificatePath : "",
    keyPath: item.TLSMode === "files" ? item.KeyPath : "",
    upMbps: item.UpMbps,
    downMbps: item.DownMbps,
    obfsType: item.ObfsType,
  };
}

const FIELD_LABELS: Record<string, string> = {
  protocol: "protocol",
  listenV4: "Inbound IPv4",
  listenV6: "Inbound IPv6",
  method: "Shadowsocks method",
  muxPadding: "multiplex padding",
  muxBrutal: "TCP Brutal",
  muxBrutalUp: "TCP Brutal upload rate",
  muxBrutalDown: "TCP Brutal download rate",
  tlsMode: "certificate mode",
  serverName: "TLS certificate domain/IP",
  email: "ACME email",
  certificatePath: "certificate path",
  keyPath: "private-key path",
  upMbps: "Hysteria2 upload rate",
  downMbps: "Hysteria2 download rate",
  obfsType: "Hysteria2 obfuscation",
};

interface ListenerEditorProps {
  value: EndpointDraft;
  onChange: (next: EndpointDraft) => void;
  agentId: string;
  parentAgentId?: string;
  allowReverse?: boolean;
  reverseOnlyDestination?: boolean;
  currentListenerId?: string;
  catalog: ListenerOptionView[];
  interfaceV4?: string[] | null;
  interfaceV6?: string[] | null;
  interfaceBindings?: Record<string, string> | null;
  parentInterfaceV4?: string[] | null;
  parentInterfaceV6?: string[] | null;
  peeringProbeUrl?: string;
  showFamilyAndMux?: boolean;
  onConflictChange?: (conflict: string) => void;
  onPeeringBestLatency?: (agentId: string, status: string, detail: string) => void;
}

export const ListenerEditor: React.FC<ListenerEditorProps> = ({
  value,
  onChange,
  agentId,
  parentAgentId = "",
  allowReverse = false,
  reverseOnlyDestination = false,
  currentListenerId = "",
  catalog,
  interfaceV4,
  interfaceV6,
  interfaceBindings,
  parentInterfaceV4,
  parentInterfaceV6,
  peeringProbeUrl,
  showFamilyAndMux = true,
  onConflictChange,
  onPeeringBestLatency,
}) => {
  const { t, locale, session } = useApp();
  const isReverse = allowReverse ? reverseOnlyDestination : value.protocol === "reverse_wireguard";
  const detectedV4 = interfaceV4 || [];
  const detectedV6 = interfaceV6 || [];
  const parentV4 = parentInterfaceV4 || [];
  const parentV6 = parentInterfaceV6 || [];

  // Automatically enforce reverse_wireguard when destination is reverse-only.
  useEffect(() => {
    if (!allowReverse) return;
    if (reverseOnlyDestination && value.protocol !== "reverse_wireguard") {
      onChange({
        ...value,
        protocol: "reverse_wireguard",
        listen: "::",
        listen_v4: "",
        listen_v6: "",
        source_address: "",
        listen_port: Number(value.listen_port) < 1024 ? "51820" : value.listen_port,
      });
    } else if (!reverseOnlyDestination && value.protocol === "reverse_wireguard") {
      onChange({
        ...value,
        protocol: "anytls",
      });
    }
  }, [allowReverse, reverseOnlyDestination]);

  const ownerAgent = value.protocol === "reverse_wireguard" ? parentAgentId || agentId : agentId;

  const [hostPorts, setHostPorts] = useState<HostListeningSocketView[]>([]);
  const [hostPortsLoading, setHostPortsLoading] = useState(false);
  const [hostPortsSupported, setHostPortsSupported] = useState(false);
  const hostPortsAbortRef = useRef<AbortController | null>(null);

  const scanHostPorts = useCallback(async (targetAgent: string) => {
    hostPortsAbortRef.current?.abort();
    if (!targetAgent) {
      setHostPorts([]);
      setHostPortsSupported(false);
      setHostPortsLoading(false);
      return;
    }
    const controller = new AbortController();
    hostPortsAbortRef.current = controller;
    setHostPortsLoading(true);
    try {
      const res = await fetchJSON<HostPortsResponseView>(
        `/api/agents/${encodeURIComponent(targetAgent)}/host-ports`,
        { signal: controller.signal },
      );
      if (controller.signal.aborted) return;
      setHostPortsSupported(Boolean(res.online && res.supported && !res.error));
      setHostPorts(Array.isArray(res.sockets) ? res.sockets : []);
    } catch {
      if (controller.signal.aborted) return;
      setHostPortsSupported(false);
      setHostPorts([]);
    } finally {
      if (!controller.signal.aborted) setHostPortsLoading(false);
    }
  }, []);

  useEffect(() => {
    void scanHostPorts(ownerAgent);
    return () => {
      hostPortsAbortRef.current?.abort();
    };
  }, [ownerAgent, scanHostPorts]);

  const availablePresets = useMemo(
    () =>
      catalog.filter(
        (item) =>
          item.AgentID === ownerAgent &&
          (item.Protocol === "reverse_wireguard") === isReverse &&
          (showFamilyAndMux || item.Protocol !== "smart") &&
          (item.TLSMode !== "files" || item.ID === currentListenerId),
      ),
    [catalog, ownerAgent, isReverse, showFamilyAndMux, currentListenerId],
  );

  const [selectedPresetId, setSelectedPresetId] = useState<string>("manual");

  // Keep preset selection aligned when ownerAgent or reverse mode changes.
  useEffect(() => {
    if (selectedPresetId !== "manual" && !availablePresets.some((p) => p.ID === selectedPresetId)) {
      setSelectedPresetId("manual");
    }
  }, [availablePresets, selectedPresetId]);

  const selectedPreset = useMemo(
    () => availablePresets.find((p) => p.ID === selectedPresetId) || null,
    [availablePresets, selectedPresetId],
  );

  const applyPreset = (presetId: string) => {
    setSelectedPresetId(presetId);
    const preset = availablePresets.find((p) => p.ID === presetId);
    if (!preset) return;
    onChange({
      ...value,
      protocol: preset.Protocol,
      listen: preset.Listen,
      listen_v4: preset.ListenV4 || "",
      listen_v6: preset.ListenV6 || "",
      listen_port: String(preset.ListenPort),
      method: preset.Method || value.method,
      mux_padding: preset.MuxPadding ? "1" : "0",
      mux_brutal: preset.MuxBrutal ? "1" : "0",
      mux_brutal_up_mbps: preset.MuxBrutalUp ? String(preset.MuxBrutalUp) : "",
      mux_brutal_down_mbps: preset.MuxBrutalDown ? String(preset.MuxBrutalDown) : "",
      tls_mode: preset.TLSMode || value.tls_mode,
      server_name: preset.ServerName || "",
      email: preset.Email || "",
      certificate_path: preset.CertificatePath || "",
      key_path: preset.KeyPath || "",
      up_mbps: preset.UpMbps ? String(preset.UpMbps) : "",
      down_mbps: preset.DownMbps ? String(preset.DownMbps) : "",
      obfs_type: preset.ObfsType || "",
    });
  };

  const statusInfo = useMemo(() => {
    if (selectedPreset) {
      return {
        kind: "compatible" as const,
        title: "",
        message: t("Using the existing physical listener keeps all shared settings consistent."),
        conflict: "",
      };
    }
    const candidate = normalizeCandidate(value);
    if (!ownerAgent || !candidate.listen || !candidate.port) {
      return {
        kind: "" as const,
        title: "",
        message: t("Select an Agent and complete the socket to check availability."),
        conflict: "",
      };
    }
    if (candidate.port === 80) {
      const msg = t("Port 80 is reserved for ACME HTTP-01 and cannot be used by a proxy inbound.");
      return {
        kind: "conflict" as const,
        title: t("Reserved port"),
        message: msg,
        conflict: msg,
      };
    }
    if (candidate.port === 20045) {
      const msg = t("Port 20045 is reserved for inter-server TCP latency probes.");
      return {
        kind: "conflict" as const,
        title: t("Reserved port"),
        message: msg,
        conflict: msg,
      };
    }
    const others = catalog.filter((preset) => preset.AgentID === ownerAgent && preset.ID !== currentListenerId);
    const fields = compatibilityFields(candidate.protocol);

    const compatible = others.find((preset) => {
      const other = listenerToNormalized(preset);
      if (other.protocol !== candidate.protocol) return false;
      return fields.every(
        (field) => String((candidate as Record<string, unknown>)[field] ?? "") === String((other as Record<string, unknown>)[field] ?? ""),
      );
    });
    if (compatible) {
      return {
        kind: "compatible" as const,
        title: t("Listener available"),
        message:
          locale === "zh-CN"
            ? `与“${compatible.Label}”完全兼容，可直接在上方选择并复用。`
            : `Fully compatible with “${compatible.Label}”. Select it above to reuse the listener.`,
        conflict: "",
      };
    }

    const conflict = others.find(
      (preset) =>
        listenersOverlap(candidate, listenerToNormalized(preset)) ||
        (candidate.port === preset.ListenPort &&
          (candidate.protocol === "reverse_wireguard" || preset.Protocol === "reverse_wireguard") &&
          candidate.protocol !== "anytls" &&
          preset.Protocol !== "anytls"),
    );
    if (conflict) {
      const other = listenerToNormalized(conflict);
      const diffs =
        candidate.protocol === other.protocol
          ? fields
              .filter(
                (field) =>
                  field !== "listen" &&
                  field !== "port" &&
                  String((candidate as Record<string, unknown>)[field] ?? "") !==
                    String((other as Record<string, unknown>)[field] ?? ""),
              )
              .map((field) => t(FIELD_LABELS[field] || field))
          : [t("protocol")];
      const fieldList = diffs.join(locale === "zh-CN" ? "、" : ", ");
      const msg =
        locale === "zh-CN"
          ? `“${conflict.Label}”已使用同一监听地址与端口，但${fieldList}不同。请复用该监听器，或更换地址/端口。`
          : `“${conflict.Label}” uses the same socket, but these settings differ: ${fieldList}. Reuse that listener or choose another address or port.`;
      return {
        kind: "conflict" as const,
        title: t("Listener conflict"),
        message: msg,
        conflict: msg,
      };
    }

    const hostConflict = findHostPortConflict(candidate, hostPorts, interfaceBindings);
    if (hostConflict) {
      const protoLabel = hostConflict.network.toUpperCase();
      const msg =
        locale === "zh-CN"
          ? `端口 ${hostConflict.port}（${protoLabel}）已被本机其他进程占用（${hostConflict.address}），请更换端口或选择其他网卡地址。`
          : `Port ${hostConflict.port} (${protoLabel}) is already in use by another process on this server (${hostConflict.address}). Choose another port or interface address.`;
      return {
        kind: "conflict" as const,
        title: t("Port in use on host"),
        message: msg,
        conflict: msg,
      };
    }

    const current = catalog.find((preset) => preset.ID === currentListenerId && preset.AgentID === ownerAgent);
    if (current && current.ReferenceCount > 1) {
      return {
        kind: "warning" as const,
        title: t("Shared listener"),
        message:
          locale === "zh-CN"
            ? `该监听器由 ${current.ReferenceCount} 个配置共享；保存后会同步更新全部引用。`
            : `This listener is shared by ${current.ReferenceCount} configurations. Saving updates every reference together.`,
        conflict: "",
      };
    }
    if (current) {
      return {
        kind: "compatible" as const,
        title: t("Listener ready"),
        message: t("Saving will update this physical listener atomically."),
        conflict: "",
      };
    }
    return {
      kind: "compatible" as const,
      title: t("Listener ready"),
      message: hostPortsLoading
        ? t("Checking host port usage…")
        : hostPortsSupported
          ? t("This socket is available on this server for a new physical listener.")
          : t("This socket is available for a new physical listener."),
      conflict: "",
    };
  }, [selectedPreset, value, ownerAgent, catalog, currentListenerId, hostPorts, hostPortsLoading, hostPortsSupported, interfaceBindings, locale, t]);

  useEffect(() => {
    onConflictChange?.(statusInfo.conflict);
  }, [statusInfo.conflict, onConflictChange]);

  const protocolOptions = useMemo(() => {
    const opts = [
      ...(showFamilyAndMux
        ? [{ value: "smart", label: "Smart", disabled: allowReverse && isReverse, hidden: allowReverse && isReverse }]
        : []),
      { value: "shadowsocks", label: "Shadowsocks 2022", disabled: allowReverse && isReverse, hidden: allowReverse && isReverse },
      { value: "anytls", label: "AnyTLS", disabled: allowReverse && isReverse, hidden: allowReverse && isReverse },
      { value: "hysteria2", label: "Hysteria2", disabled: allowReverse && isReverse, hidden: allowReverse && isReverse },
    ];
    if (allowReverse || value.protocol === "reverse_wireguard") {
      opts.push({
        value: "reverse_wireguard",
        label: t("Reverse WireGuard + SOCKS5"),
        disabled: allowReverse && !isReverse,
        hidden: allowReverse && !isReverse,
      });
    }
    return opts;
  }, [allowReverse, isReverse, showFamilyAndMux, value.protocol, t]);

  const showSmart = value.protocol === "smart";
  const showTLS = value.protocol === "anytls" || value.protocol === "hysteria2" || showSmart;
  const showSS = value.protocol === "shadowsocks";
  const showSSMethod = showSS || showSmart;
  const showHy2 = value.protocol === "hysteria2";
  const showRevWG = value.protocol === "reverse_wireguard";

  const showEntryInboundIPPickers =
    !showFamilyAndMux &&
    !selectedPreset &&
    !showRevWG &&
    (detectedV4.length > 0 || detectedV6.length > 0 || Boolean(value.listen_v4 || value.listen_v6));

  const renderEntryInboundIPPickers = () => (
    <InboundIPFields
      listenV4={value.listen_v4}
      listenV6={value.listen_v6}
      onChangeV4={(listen_v4) =>
        onChange({ ...value, listen_v4, listen: listen_v4 || value.listen_v6 ? "::" : value.listen })
      }
      onChangeV6={(listen_v6) =>
        onChange({ ...value, listen_v6, listen: value.listen_v4 || listen_v6 ? "::" : value.listen })
      }
      interfaceV4={detectedV4}
      interfaceV6={detectedV6}
      interfaceBindings={interfaceBindings}
    />
  );

  // Live on-demand peering latency probes across all (parentIP -> childIP) pairs.
  const [peeringPairs, setPeeringPairs] = useState<PeeringProbePairView[] | null>(null);
  const [peeringLoading, setPeeringLoading] = useState(false);
  const peeringAbortRef = useRef<AbortController | null>(null);
  const onPeeringBestLatencyRef = useRef(onPeeringBestLatency);
  onPeeringBestLatencyRef.current = onPeeringBestLatency;

  const runPeeringProbe = useCallback(async () => {
    if (!showFamilyAndMux || showRevWG || !peeringProbeUrl || !agentId) {
      setPeeringPairs(null);
      setPeeringLoading(false);
      return;
    }
    peeringAbortRef.current?.abort();
    const controller = new AbortController();
    peeringAbortRef.current = controller;
    setPeeringLoading(true);
    try {
      const body = new URLSearchParams({
        csrf_token: session.csrfToken || "",
        agent_id: agentId,
      });
      const res = await fetchJSON<PeeringProbeResponseView>(peeringProbeUrl, {
        method: "POST",
        headers: { "Content-Type": "application/x-www-form-urlencoded;charset=UTF-8" },
        body,
        signal: controller.signal,
      });
      const nextPairs = res.pairs || [];
      setPeeringPairs(nextPairs);
      const best = nextPairs[0];
      const notifyBest = onPeeringBestLatencyRef.current;
      if (best && notifyBest) {
        if (best.status === "reachable" || best.status === "reference") {
          notifyBest(agentId, best.status, `${best.label} · TCP`);
        } else if (best.status === "unreachable") {
          notifyBest(agentId, "unreachable", "Unavailable");
        }
      }
    } catch (err) {
      if (err instanceof DOMException && err.name === "AbortError") return;
      setPeeringPairs(null);
    } finally {
      if (!controller.signal.aborted) {
        setPeeringLoading(false);
      }
    }
  }, [showFamilyAndMux, showRevWG, peeringProbeUrl, agentId, session.csrfToken]);

  useEffect(() => {
    setPeeringPairs(null);
    if (!showFamilyAndMux || showRevWG || !peeringProbeUrl || !agentId) {
      setPeeringLoading(false);
      return;
    }
    const timer = window.setTimeout(() => void runPeeringProbe(), 150);
    return () => {
      window.clearTimeout(timer);
      peeringAbortRef.current?.abort();
    };
  }, [runPeeringProbe, showFamilyAndMux, showRevWG, peeringProbeUrl, agentId]);

  const staticPeeringPairs = useMemo<PeeringProbePairView[]>(() => {
    const list: PeeringProbePairView[] = [];
    const build = (family: "ipv4" | "ipv6", pList: string[], cList: string[]) => {
      if (cList.length === 0) return;
      const srcs = pList.length > 0 ? pList : [""];
      for (const src of srcs) {
        for (const dst of cList) {
          list.push({
            source: src,
            target: dst,
            target_local: true,
            family,
            status: "pending",
            label: "",
            duration_ms: -1,
          });
        }
      }
    };
    build("ipv4", parentV4, detectedV4);
    build("ipv6", parentV6, detectedV6);
    return list;
  }, [parentV4, parentV6, detectedV4, detectedV6]);

  const effectivePeeringPairs = useMemo(() => {
    const base = peeringPairs !== null ? peeringPairs : staticPeeringPairs;
    if (!selectedPreset) return base;
    if (selectedPreset.ListenV4 && !selectedPreset.ListenV6) {
      return base.filter((p) => p.family === "ipv4" && p.target === selectedPreset.ListenV4);
    }
    if (selectedPreset.ListenV6 && !selectedPreset.ListenV4) {
      return base.filter((p) => p.family === "ipv6" && p.target === selectedPreset.ListenV6);
    }
    if (selectedPreset.ListenV4 && selectedPreset.ListenV6) {
      return base.filter(
        (p) =>
          (p.family === "ipv4" && p.target === selectedPreset.ListenV4) ||
          (p.family === "ipv6" && p.target === selectedPreset.ListenV6),
      );
    }
    return base;
  }, [peeringPairs, staticPeeringPairs, selectedPreset]);

  const encodePeerValue = (family: string, source: string, target: string, targetLocal: boolean) =>
    `peer|${family}|${source}|${targetLocal ? target : ""}`;

  const relayIpValue = (() => {
    if (!showRevWG) {
      const target = value.listen_v4 || value.listen_v6 || "";
      const source = value.source_address || "";
      if (target || source) {
        const fam = value.listen_v4 ? "ipv4" : value.listen_v6 ? "ipv6" : value.family === "ipv6" ? "ipv6" : "ipv4";
        return encodePeerValue(fam, source, target, Boolean(target));
      }
    }
    if (value.family === "ipv4") return "family:ipv4";
    if (value.family === "ipv6") return "family:ipv6";
    return "";
  })();

  const relayIpOptions = useMemo<SelectOption[]>(() => {
    const opts: SelectOption[] = [{ value: "", label: t("Automatic") }];
    if (!showRevWG && effectivePeeringPairs.length > 0) {
      const seenValues = new Set<string>([""]);
      for (const pair of effectivePeeringPairs) {
        const val = encodePeerValue(pair.family, pair.source, pair.target, pair.target_local);
        if (seenValues.has(val)) continue;
        seenValues.add(val);
        const famLabel = pair.family === "ipv6" ? "IPv6" : "IPv4";
        const srcLabel = pair.source || t("OS default");
        const latencyLabel = pair.label && pair.label !== "—" ? `${t(pair.label)} · ${famLabel}` : famLabel;
        opts.push({
          value: val,
          label: `${srcLabel} → ${pair.target}`,
          detail: latencyLabel,
          status: pair.status !== "pending" ? pair.status : undefined,
        });
      }
      if (relayIpValue && !seenValues.has(relayIpValue)) {
        if (relayIpValue.startsWith("peer|")) {
          const [, fam, src, dst] = relayIpValue.split("|");
          const famLabel = fam === "ipv6" ? "IPv6" : "IPv4";
          const parentList = fam === "ipv6" ? parentV6 : parentV4;
          const childList = fam === "ipv6" ? detectedV6 : detectedV4;
          const matchingPairs = effectivePeeringPairs.filter(
            (p) => p.family === fam && (!src || p.source === src) && (!dst || p.target === dst),
          );
          const srcAvailable = !src || parentList.includes(src) || matchingPairs.some((p) => p.source === src);
          const dstAvailable = !dst || childList.includes(dst) || matchingPairs.some((p) => p.target === dst);
          let detail = t("Unavailable");
          let status: SelectOption["status"];
          if (srcAvailable && dstAvailable) {
            if (matchingPairs.length === 1) {
              const only = matchingPairs[0];
              detail = only.label && only.label !== "—" ? `${t(only.label)} · ${famLabel}` : famLabel;
              status = only.status !== "pending" ? only.status : undefined;
            } else {
              detail = famLabel;
            }
          }
          opts.push({
            value: relayIpValue,
            label: `${src || t("OS default")} → ${dst || famLabel}`,
            detail,
            status,
          });
        } else if (relayIpValue === "family:ipv4") {
          opts.push({ value: "family:ipv4", label: "IPv4", detail: t("Automatic") });
        } else if (relayIpValue === "family:ipv6") {
          opts.push({ value: "family:ipv6", label: "IPv6", detail: t("Automatic") });
        }
      }
      return opts;
    }
    opts.push({ value: "family:ipv4", label: "IPv4" });
    opts.push({ value: "family:ipv6", label: "IPv6" });
    return opts;
  }, [showRevWG, effectivePeeringPairs, relayIpValue, parentV4, parentV6, detectedV4, detectedV6, t]);

  const handleRelayIpChange = (next: string) => {
    if (next.startsWith("peer|")) {
      const [, fam, src, dst] = next.split("|");
      if (selectedPreset) {
        onChange({
          ...value,
          source_address: src || "",
          family: fam === "ipv6" ? "ipv6" : "ipv4",
        });
      } else {
        onChange({
          ...value,
          listen: "::",
          listen_v4: fam === "ipv4" ? dst || "" : "",
          listen_v6: fam === "ipv6" ? dst || "" : "",
          source_address: src || "",
          family: fam === "ipv6" ? "ipv6" : "ipv4",
        });
      }
    } else if (next === "family:ipv4") {
      onChange({ ...value, listen_v4: "", listen_v6: "", source_address: "", family: "ipv4" });
    } else if (next === "family:ipv6") {
      onChange({ ...value, listen_v4: "", listen_v6: "", source_address: "", family: "ipv6" });
    } else {
      onChange({ ...value, listen: "::", listen_v4: "", listen_v6: "", source_address: "", family: "auto" });
    }
  };

  const showRelayIpField = showFamilyAndMux;

  const renderHysteria2Options = () => (
    <div className="builder-fields">
      <label className="field">
        <span>
          {t("Upload Mbps")} <span className="field__optional">{t("Optional")}</span>
        </span>
        <input
          type="number"
          min={0}
          max={1000000}
          value={value.up_mbps}
          onChange={(e) => onChange({ ...value, up_mbps: e.target.value })}
        />
      </label>
      <label className="field">
        <span>
          {t("Download Mbps")} <span className="field__optional">{t("Optional")}</span>
        </span>
        <input
          type="number"
          min={0}
          max={1000000}
          value={value.down_mbps}
          onChange={(e) => onChange({ ...value, down_mbps: e.target.value })}
        />
      </label>
      <label className="field">
        <span>{t("Obfuscation")}</span>
        <SelectBox
          searchable={false}
          value={value.obfs_type}
          onChange={(obfs_type) => onChange({ ...value, obfs_type })}
          options={[
            { value: "", label: t("Disabled") },
            { value: "salamander", label: "Salamander" },
            { value: "gecko", label: "Gecko" },
          ]}
        />
      </label>
    </div>
  );

  const hasAdvancedContent = Boolean(showFamilyAndMux && (showSS || (!selectedPreset && showHy2)));
  const hasCustomAdvanced = Boolean(
    hasAdvancedContent &&
      ((showSS && value.mux_enabled === "1") ||
        (!selectedPreset && showHy2 && (value.up_mbps || value.down_mbps || value.obfs_type))),
  );
  const [advancedOpen, setAdvancedOpen] = useState(hasCustomAdvanced);

  useEffect(() => {
    if (hasCustomAdvanced) setAdvancedOpen(true);
  }, [hasCustomAdvanced]);

  const advancedSummaryParts: string[] = [];
  if (showFamilyAndMux && showSS && value.mux_enabled === "1") {
    advancedSummaryParts.push("smux");
  }
  if (!selectedPreset && showHy2) {
    if (value.obfs_type) advancedSummaryParts.push(value.obfs_type);
    if (value.up_mbps || value.down_mbps) {
      advancedSummaryParts.push(`${value.up_mbps || "—"}↑/${value.down_mbps || "—"}↓ Mbps`);
    }
  }

  const showAdvancedSection = hasAdvancedContent;

  return (
    <>
      <div className="proxy-listener-editor">
        <div className="proxy-listener-picker">
          {availablePresets.length > 0 && (
            <label className="field">
              <span>{t("Physical listener")}</span>
              <SelectBox
                value={selectedPresetId}
                onChange={applyPreset}
                options={[
                  { value: "manual", label: t("Configure manually") },
                  ...availablePresets.map((p) => ({ value: p.ID, label: p.Label })),
                ]}
              />
            </label>
          )}
          <div
            className={`proxy-listener-status ${statusInfo.kind ? `is-${statusInfo.kind}` : ""}`}
            role="status"
            aria-live="polite"
          >
            <span className="proxy-listener-status__copy">
              {statusInfo.title && <strong>{statusInfo.title}</strong>}
              <span>{statusInfo.message}</span>
            </span>
            {ownerAgent && !selectedPreset && (hostPortsSupported || hostPortsLoading) && (
              <button
                type="button"
                className="button-link"
                disabled={hostPortsLoading}
                onClick={() => void scanHostPorts(ownerAgent)}
              >
                {hostPortsLoading ? t("Scanning…") : t("Rescan ports")}
              </button>
            )}
          </div>
        </div>

        {selectedPreset && (
          <div className="proxy-listener-summary">
            <strong>
              {selectedPreset.ProtocolLabel} {t("on")}{" "}
              {selectedPreset.ListenV4 || selectedPreset.ListenV6
                ? boundAddresses(selectedPreset.Listen, selectedPreset.ListenV4 || "", selectedPreset.ListenV6 || "").join(" + ")
                : selectedPreset.Listen}
              :{selectedPreset.ListenPort}
            </strong>
            <span>
              {selectedPreset.Protocol === "reverse_wireguard"
                ? t("Parent WireGuard UDP port")
                : selectedPreset.Protocol === "shadowsocks"
                  ? selectedPreset.Method.replace("2022-blake3-", "")
                  : selectedPreset.Protocol === "smart"
                    ? `${selectedPreset.TLSMode.replace("_", "-")} · ${selectedPreset.ServerName || t("TLS certificate domain/IP pending")} · ${selectedPreset.Method.replace("2022-blake3-", "")}`
                    : `${selectedPreset.TLSMode.replace("_", "-")} · ${selectedPreset.ServerName || t("TLS certificate domain/IP pending")}`}
              {" · "}
              {locale === "zh-CN"
                ? `由 ${selectedPreset.ReferenceCount} 个逻辑引用共享`
                : `shared by ${selectedPreset.ReferenceCount} logical reference${selectedPreset.ReferenceCount === 1 ? "" : "s"}`}
            </span>
          </div>
        )}

        {selectedPreset && !showFamilyAndMux && showSS && (
          <label className="field">
            <span>{t("Multiplex")}</span>
            <SelectBox
              searchable={false}
              value={value.mux_enabled}
              onChange={(mux_enabled) => onChange({ ...value, mux_enabled })}
              options={[
                { value: "0", label: t("Disabled") },
                { value: "1", label: t("Enabled (smux)") },
              ]}
            />
          </label>
        )}

        {selectedPreset && showRelayIpField && (
          <div className="field">
            <div className="field__label-row">
              <span>{t("Relay peering")}</span>
              {!showRevWG && peeringProbeUrl && agentId && (
                <button
                  type="button"
                  className="button-link"
                  disabled={peeringLoading}
                  onClick={() => void runPeeringProbe()}
                >
                  {peeringLoading ? t("Measuring…") : t("Probe Again")}
                </button>
              )}
            </div>
            <SelectBox
              searchable={relayIpOptions.length > 6}
              value={relayIpValue}
              onChange={handleRelayIpChange}
              options={relayIpOptions}
            />
          </div>
        )}

        {!selectedPreset && (
          <div className="stack" data-proxy-listener-fields="">
            <div className="builder-fields">
              <label className="field">
                <span>{t("Protocol")}</span>
                <SelectBox
                  searchable={false}
                  value={value.protocol}
                  onChange={(protocol) => onChange({ ...value, protocol })}
                  options={protocolOptions}
                />
              </label>
              <label className="field">
                <span>{t(showRevWG ? "Parent WireGuard UDP port" : "Listen port")}</span>
                <div className="input-with-action">
                  <input
                    type="number"
                    min={showRevWG ? 1024 : 1}
                    max={65535}
                    value={value.listen_port}
                    onChange={(e) => onChange({ ...value, listen_port: e.target.value })}
                    required
                  />
                  <button
                    type="button"
                    className="button button--secondary button--small"
                    title={t("Pick an unused port on this Server")}
                    onClick={() => {
                      const nextPort = suggestFreePort(
                        ownerAgent,
                        value.protocol,
                        value.listen || "::",
                        catalog,
                        currentListenerId,
                        Number(value.listen_port || 0),
                        value.listen_v4,
                        value.listen_v6,
                        hostPorts,
                        interfaceBindings,
                      );
                      onChange({ ...value, listen_port: String(nextPort) });
                    }}
                  >
                    {t("Random")}
                  </button>
                </div>
                <small>{t("Ports 80 (ACME) and 20045 (latency probe) are reserved.")}</small>
              </label>
            </div>

            {showEntryInboundIPPickers && renderEntryInboundIPPickers()}

            {showRelayIpField && (
              <div className="field">
                <div className="field__label-row">
                  <span>{t("Relay peering")}</span>
                  {!showRevWG && peeringProbeUrl && agentId && (
                    <button
                      type="button"
                      className="button-link"
                      disabled={peeringLoading}
                      onClick={() => void runPeeringProbe()}
                    >
                      {peeringLoading ? t("Measuring…") : t("Probe Again")}
                    </button>
                  )}
                </div>
                <SelectBox
                  searchable={relayIpOptions.length > 6}
                  value={relayIpValue}
                  onChange={handleRelayIpChange}
                  options={relayIpOptions}
                />
                <small>
                  {showRevWG
                    ? t("Address family used by the child Server to dial the parent WireGuard port.")
                    : t("Peering paths between parent and destination IPs, sorted from lowest to highest latency.")}
                </small>
              </div>
            )}

            {showRevWG && (
              <p className="help-text">
                {t("WireGuard listens on the parent Server's UDP port. SOCKS5 stays private on the child. UDP traffic uses UDP-over-TCP.")}
              </p>
            )}

            {showSmart && (
              <p className="help-text">
                {t("TCP uses AnyTLS with TCP keepalive and an idle session pool sized to entrance users × 10; UDP uses raw Shadowsocks 2022 on the same port without affecting routing rules.")}
              </p>
            )}

            {showSSMethod && (
              <div className={!showFamilyAndMux ? "builder-fields" : undefined}>
                <label className="field">
                  <span>{t(showSmart ? "UDP cipher (SS2022)" : "Method")}</span>
                  <SelectBox
                    searchable={false}
                    value={value.method}
                    onChange={(method) => onChange({ ...value, method })}
                    options={[
                      { value: "2022-blake3-aes-128-gcm", label: "AES-128-GCM" },
                      { value: "2022-blake3-aes-256-gcm", label: "AES-256-GCM" },
                      { value: "2022-blake3-chacha20-poly1305", label: "ChaCha20-Poly1305" },
                    ]}
                  />
                </label>
                {!showFamilyAndMux && showSS && (
                  <label className="field">
                    <span>{t("Multiplex")}</span>
                    <SelectBox
                      searchable={false}
                      value={value.mux_enabled}
                      onChange={(mux_enabled) => onChange({ ...value, mux_enabled })}
                      options={[
                        { value: "0", label: t("Disabled") },
                        { value: "1", label: t("Enabled (smux)") },
                      ]}
                    />
                  </label>
                )}
              </div>
            )}

            {showTLS && (
              <div className="builder-fields">
                <label className="field">
                  <span>{t("Certificate mode")}</span>
                  <SelectBox
                    searchable={false}
                    value={value.tls_mode}
                    onChange={(tls_mode) => onChange({ ...value, tls_mode })}
                    options={[
                      { value: "acme", label: "ACME (Let's Encrypt)" },
                      { value: "self_signed", label: t("Self-signed by Agent") },
                      ...(value.tls_mode === "files"
                        ? [{ value: "files", label: t("Legacy file certificate"), hidden: true }]
                        : []),
                    ]}
                  />
                </label>
                <label className="field">
                  <span>{t("TLS Certificate Domain/IP")}</span>
                  <input
                    value={value.server_name}
                    onChange={(e) => onChange({ ...value, server_name: e.target.value })}
                    placeholder="proxy.example.com"
                    required={value.tls_mode === "acme" || value.tls_mode === "self_signed"}
                  />
                </label>
                {value.tls_mode === "acme" && (
                  <label className="field">
                    <span>{t("ACME email")}</span>
                    <input
                      type="email"
                      value={value.email}
                      onChange={(e) => onChange({ ...value, email: e.target.value })}
                      placeholder="admin@example.com"
                      required
                    />
                  </label>
                )}
              </div>
            )}

            {!showFamilyAndMux && showHy2 && renderHysteria2Options()}
          </div>
        )}
      </div>

      {showAdvancedSection && (
        <details
          className="listener-advanced"
          open={advancedOpen}
          onToggle={(e) => setAdvancedOpen((e.currentTarget as HTMLDetailsElement).open)}
        >
          <summary>
            <span>{t("Advanced options")}</span>
            {advancedSummaryParts.length > 0 && (
              <small className="muted">{advancedSummaryParts.join(" · ")}</small>
            )}
          </summary>
          <div className="listener-advanced__body stack">
            {showFamilyAndMux && showSS && (
              <label className="field">
                <span>{t("Link multiplex")}</span>
                <SelectBox
                  searchable={false}
                  value={value.mux_enabled}
                  onChange={(mux_enabled) => onChange({ ...value, mux_enabled })}
                  options={[
                    { value: "0", label: t("Disabled") },
                    { value: "1", label: t("Enabled (smux)") },
                  ]}
                />
              </label>
            )}

            {!selectedPreset && showHy2 && renderHysteria2Options()}
          </div>
        </details>
      )}
    </>
  );
};

interface InboundIPFieldsProps {
  listenV4: string;
  listenV6: string;
  onChangeV4: (next: string) => void;
  onChangeV6: (next: string) => void;
  interfaceV4?: string[] | null;
  interfaceV6?: string[] | null;
  interfaceBindings?: Record<string, string> | null;
  disabled?: boolean;
}

export const InboundIPFields: React.FC<InboundIPFieldsProps> = ({
  listenV4,
  listenV6,
  onChangeV4,
  onChangeV6,
  interfaceV4,
  interfaceV6,
  interfaceBindings,
  disabled = false,
}) => {
  const { t } = useApp();
  const detectedV4 = interfaceV4 || [];
  const detectedV6 = interfaceV6 || [];
  const showV4 = detectedV4.length > 0 || Boolean(listenV4);
  const showV6 = detectedV6.length > 0 || Boolean(listenV6);
  if (!showV4 && !showV6) return null;
  const hasPinned = Boolean(listenV4 || listenV6);

  return (
    <div className="builder-fields">
      {showV4 && (
        <label className="field">
          <span>{t("Inbound IPv4")}</span>
          <SelectBox
            searchable={false}
            disabled={disabled}
            value={listenV4}
            onChange={onChangeV4}
            options={[
              {
                value: "",
                label: hasPinned && !listenV4 ? t("Disabled (not bound)") : t("All interfaces (::)"),
              },
              ...detectedV4.map((ip) => ({
                value: ip,
                label: ip,
                detail: interfaceBindings?.[ip] || undefined,
              })),
              ...(listenV4 && !detectedV4.includes(listenV4)
                ? [{ value: listenV4, label: listenV4, detail: t("Unavailable") }]
                : []),
            ]}
          />
        </label>
      )}
      {showV6 && (
        <label className="field">
          <span>{t("Inbound IPv6")}</span>
          <SelectBox
            searchable={false}
            disabled={disabled}
            value={listenV6}
            onChange={onChangeV6}
            options={[
              {
                value: "",
                label: hasPinned && !listenV6 ? t("Disabled (not bound)") : t("All interfaces (::)"),
              },
              ...detectedV6.map((ip) => ({
                value: ip,
                label: ip,
                detail: interfaceBindings?.[ip] || undefined,
              })),
              ...(listenV6 && !detectedV6.includes(listenV6)
                ? [{ value: listenV6, label: listenV6, detail: t("Unavailable") }]
                : []),
            ]}
          />
        </label>
      )}
    </div>
  );
};

interface OutboundIPFieldsProps {
  outboundV4: string;
  outboundV6: string;
  onChangeV4: (next: string) => void;
  onChangeV6: (next: string) => void;
  interfaceV4?: string[] | null;
  interfaceV6?: string[] | null;
  interfaceBindings?: Record<string, string> | null;
  disabled?: boolean;
}

export const OutboundIPFields: React.FC<OutboundIPFieldsProps> = ({
  outboundV4,
  outboundV6,
  onChangeV4,
  onChangeV6,
  interfaceV4,
  interfaceV6,
  interfaceBindings,
  disabled = false,
}) => {
  const { t } = useApp();
  const detectedV4 = interfaceV4 || [];
  const detectedV6 = interfaceV6 || [];
  const showV4 = detectedV4.length > 0 || Boolean(outboundV4);
  const showV6 = detectedV6.length > 0 || Boolean(outboundV6);
  if (!showV4 && !showV6) return null;

  return (
    <div className="builder-fields">
      {showV4 && (
        <label className="field">
          <span>{t("Outbound IPv4")}</span>
          <SelectBox
            searchable={false}
            disabled={disabled}
            value={outboundV4}
            onChange={onChangeV4}
            options={[
              { value: "", label: t("Automatic"), detail: t("OS default") },
              ...detectedV4.map((ip) => ({
                value: ip,
                label: ip,
                detail: interfaceBindings?.[ip] || undefined,
              })),
              ...(outboundV4 && !detectedV4.includes(outboundV4)
                ? [{ value: outboundV4, label: outboundV4, detail: t("Unavailable") }]
                : []),
            ]}
          />
        </label>
      )}
      {showV6 && (
        <label className="field">
          <span>{t("Outbound IPv6")}</span>
          <SelectBox
            searchable={false}
            disabled={disabled}
            value={outboundV6}
            onChange={onChangeV6}
            options={[
              { value: "", label: t("Automatic"), detail: t("OS default") },
              ...detectedV6.map((ip) => ({
                value: ip,
                label: ip,
                detail: interfaceBindings?.[ip] || undefined,
              })),
              ...(outboundV6 && !detectedV6.includes(outboundV6)
                ? [{ value: outboundV6, label: outboundV6, detail: t("Unavailable") }]
                : []),
            ]}
          />
        </label>
      )}
    </div>
  );
};
