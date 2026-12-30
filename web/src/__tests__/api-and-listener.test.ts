import { describe, expect, it, vi } from "vitest";
import { ApiError, fetchPage, submitForm } from "../api/client";
import { endpointDraftToFields, endpointToDraft, findHostPortConflict, suggestFreePort } from "../components/ListenerEditor";
import { parseTimestamp } from "../components/LocalTime";
import { planDraftToFields, planToDraft } from "../components/MembershipPlanFields";
import { computeDropIndex, isNoOpSameListDrop, moveBetweenLists, reorderList } from "../utils/dragSort";

describe("SPA API client", () => {
  it("sends X-Theatropolis-SPA and Accept JSON headers for page loads", async () => {
    const fetchMock = vi.fn(async (_url: string, init?: RequestInit) => {
      const headers = init?.headers as Record<string, string>;
      expect(headers["X-Theatropolis-SPA"]).toBe("1");
      expect(headers.Accept).toBe("application/json");
      return new Response(JSON.stringify({ view: "servers", status: 200, locale: "en", data: { Title: "Servers" } }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });
    });
    vi.stubGlobal("fetch", fetchMock);
    const res = await fetchPage("/servers");
    expect(res.view).toBe("servers");
    expect(res.data.Title).toBe("Servers");
    vi.unstubAllGlobals();
  });

  it("handles 204 X-Theatropolis-Redirect without consuming one-time enrollment result", async () => {
    const fetchMock = vi.fn(async (_url: string, init?: RequestInit) => {
      const headers = init?.headers as Record<string, string>;
      expect(headers["X-Theatropolis-Form"]).toBe("1");
      return new Response(null, {
        status: 204,
        headers: { "X-Theatropolis-Redirect": "/servers/enrollment-result?id=one-time" },
      });
    });
    vi.stubGlobal("fetch", fetchMock);
    const res = await submitForm("/servers", { display_name: "edge" }, { csrfToken: "tok" });
    expect(res.status).toBe(204);
    expect(res.redirect).toBe("/servers/enrollment-result?id=one-time");
    vi.unstubAllGlobals();
  });

  it("propagates 401 unauthorized responses with redirect target", async () => {
    const fetchMock = vi.fn(async () =>
      new Response(JSON.stringify({ error: "unauthorized", redirect: "/login" }), {
        status: 401,
        headers: { "Content-Type": "application/json" },
      }),
    );
    vi.stubGlobal("fetch", fetchMock);
    await expect(fetchPage("/servers")).rejects.toMatchObject({
      name: "ApiError",
      status: 401,
      unauthorized: true,
      redirect: "/login",
    } satisfies Partial<ApiError>);
    vi.unstubAllGlobals();
  });

  it("propagates 409 validation errors with errorField", async () => {
    const fetchMock = vi.fn(async () =>
      new Response(JSON.stringify({ error: "Choose a different name.", errorField: "name", data: {} }), {
        status: 409,
        headers: { "Content-Type": "application/json" },
      }),
    );
    vi.stubGlobal("fetch", fetchMock);
    await expect(submitForm("/users", { name: "alice" }, { csrfToken: "tok" })).rejects.toMatchObject({
      status: 409,
      message: "Choose a different name.",
      errorField: "name",
    });
    vi.unstubAllGlobals();
  });
});

describe("Endpoint and membership plan serialization", () => {
  it("maps EndpointView cleanly to exact Go form field names", () => {
    const draft = endpointToDraft({
      AllowReverse: true,
      ParentAgentID: "parent-1",
      AgentID: "child-1",
      ListenerID: "lst_1",
      Protocol: "reverse_wireguard",
      ProtocolLabel: "Reverse WireGuard",
      Listen: "::",
      ListenPort: 51820,
      Family: "ipv4",
      Method: "2022-blake3-aes-128-gcm",
      MuxEnabled: false,
      MuxPadding: false,
      MuxBrutal: false,
      MuxBrutalUpMbps: 0,
      MuxBrutalDownMbps: 0,
      TLSMode: "self_signed",
      ServerName: "",
      Email: "",
      CertificatePath: "",
      KeyPath: "",
      UpMbps: 0,
      DownMbps: 0,
      ObfsType: "",
    });
    const fields = endpointDraftToFields(draft);
    expect(fields.protocol).toBe("reverse_wireguard");
    expect(fields.listen).toBe("::");
    expect(fields.listen_port).toBe("51820");
    expect(fields.family).toBe("ipv4");
    expect(fields.mux_enabled).toBe("0");
  });

  it("maps membership plan drafts to exact Go field names", () => {
    const fields = planDraftToFields(
      planToDraft({
        QuotaMode: "limited",
        QuotaGiB: "100",
        ExpirationMode: "finite",
        SubscriptionValue: "30",
        SubscriptionUnit: "days",
        CanExtend: true,
        QuotaLabel: "100 GiB",
        UsageLabel: "0 B",
        ResetLabel: "",
        ResetAt: "",
        ExpirationLabel: "",
        ExpirationAt: "",
        StatusLabel: "Active",
        StatusClass: "active",
      }),
    );
    expect(fields).toEqual({
      quota_mode: "limited",
      monthly_quota_gib: "100",
      expiration_mode: "finite",
      subscription_value: "30",
      subscription_unit: "days",
    });
  });
});

describe("Direction-sensitive drag sorting", () => {
  const rects = [
    { top: 0, height: 60 },
    { top: 70, height: 60 },
    { top: 140, height: 60 },
  ];

  it("advances early when dragging down and retreats early when dragging up", () => {
    // At y=95 (25px into item 1, past 35% = 91px), downward drag targets slot 2 (after item 1).
    expect(computeDropIndex(rects, 95, "down")).toBe(2);
    // At y=105 (25px up from item 1 bottom, above 65% = 109px), upward drag targets slot 1 (before item 1).
    expect(computeDropIndex(rects, 105, "up")).toBe(1);
    // Crossing the 10px gap between item 0 and item 1 never jumps to the end.
    expect(computeDropIndex(rects, 65, "down")).toBe(1);
    expect(computeDropIndex(rects, 65, "up")).toBe(1);
  });

  it("reorders within a single list and ignores no-op slots", () => {
    expect(isNoOpSameListDrop(1, 1)).toBe(true);
    expect(isNoOpSameListDrop(1, 2)).toBe(true);
    expect(reorderList(["a", "b", "c"], 0, 2)).toEqual({ list: ["b", "a", "c"], finalIndex: 1, changed: true });
    expect(reorderList(["a", "b", "c"], 2, 0)).toEqual({ list: ["c", "a", "b"], finalIndex: 0, changed: true });
    expect(reorderList(["a", "b", "c"], 1, 2)).toEqual({ list: ["a", "b", "c"], finalIndex: 1, changed: false });
  });

  it("moves items cleanly between active and inactive zones", () => {
    expect(moveBetweenLists(["a", "b"], ["c", "d"], "active", 0, "inactive", 1)).toEqual({
      active: ["b"],
      inactive: ["c", "a", "d"],
      changed: true,
    });
    expect(moveBetweenLists(["a", "b"], ["c", "d"], "inactive", 1, "active", 0)).toEqual({
      active: ["d", "a", "b"],
      inactive: ["c"],
      changed: true,
    });
  });
});

describe("Timestamp normalization and free-port suggestion", () => {
  it("parses ISO, Go UTC+8, and localized Chinese timestamps", () => {
    expect(parseTimestamp("2026-12-09T04:30:00Z")?.toISOString()).toBe("2026-12-09T04:30:00.000Z");
    expect(parseTimestamp("2026-12-09 12:30 UTC+8")?.toISOString()).toBe("2026-12-09T04:30:00.000Z");
    expect(parseTimestamp("9 Dec 2026, 12:30:15 UTC+8")?.toISOString()).toBe("2026-12-09T04:30:15.000Z");
    expect(parseTimestamp("Dec 9, 2026 12:30 (UTC+8)")?.toISOString()).toBe("2026-12-09T04:30:00.000Z");
    expect(parseTimestamp("2026年12月9日 12:30 (UTC+8)")?.toISOString()).toBe("2026-12-09T04:30:00.000Z");
    expect(parseTimestamp("not-a-date")).toBeNull();
  });

  it("suggests an unused non-reserved port on the target agent", () => {
    const port = suggestFreePort(
      "agent-1",
      "anytls",
      "::",
      [
        {
          ID: "lst-1",
          AgentID: "agent-1",
          Label: "AnyTLS :20000",
          Protocol: "anytls",
          ProtocolLabel: "AnyTLS",
          Listen: "::",
          ListenPort: 20000,
          Method: "",
          MuxPadding: false,
          MuxBrutal: false,
          MuxBrutalUp: 0,
          MuxBrutalDown: 0,
          TLSMode: "self_signed",
          ServerName: "edge.example",
          Email: "",
          CertificatePath: "",
          KeyPath: "",
          UpMbps: 0,
          DownMbps: 0,
          ObfsType: "",
          ReferenceCount: 1,
        },
      ],
      "",
      443,
    );
    expect(port).toBeGreaterThanOrEqual(10000);
    expect(port).toBeLessThanOrEqual(59999);
    expect(port).not.toBe(80);
    expect(port).not.toBe(20045);
    expect(port).not.toBe(20000);
    expect(port).not.toBe(443);
  });

  it("detects per-interface host port conflicts and respects NAT interface bindings", () => {
    const sockets = [
      { network: "tcp", address: "::", port: 443, managed: false },
      { network: "tcp", address: "127.0.0.1", port: 8080, managed: false },
      { network: "udp", address: "10.0.0.5", port: 9000, managed: false },
      { network: "tcp", address: "::", port: 8443, managed: true },
    ];
    // Wildcard :: conflicts with Caddy [::]:443 TCP and master 127.0.0.1:8080 TCP
    expect(findHostPortConflict({ protocol: "anytls", listen: "::", listenV4: "", listenV6: "", port: 443 }, sockets)?.port).toBe(443);
    expect(findHostPortConflict({ protocol: "anytls", listen: "::", listenV4: "", listenV6: "", port: 8080 }, sockets)?.address).toBe("127.0.0.1");
    // Specific public NIC IP does NOT conflict with 127.0.0.1:8080
    expect(findHostPortConflict({ protocol: "anytls", listen: "::", listenV4: "45.131.71.16", listenV6: "", port: 8080 }, sockets)).toBeNull();
    // Specific public NIC IP mapped via 1:1 NAT to 10.0.0.5 DOES conflict with UDP 10.0.0.5:9000 for hysteria2, NOT for TCP-only anytls
    expect(
      findHostPortConflict(
        { protocol: "hysteria2", listen: "::", listenV4: "159.54.178.112", listenV6: "", port: 9000 },
        sockets,
        { "159.54.178.112": "10.0.0.5" },
      )?.address,
    ).toBe("10.0.0.5");
    expect(
      findHostPortConflict(
        { protocol: "anytls", listen: "::", listenV4: "159.54.178.112", listenV6: "", port: 9000 },
        sockets,
        { "159.54.178.112": "10.0.0.5" },
      ),
    ).toBeNull();
    // Theatropolis-managed sockets are ignored here (handled by catalog compatibility check)
    expect(findHostPortConflict({ protocol: "anytls", listen: "::", listenV4: "", listenV6: "", port: 8443 }, sockets)).toBeNull();
  });
});
