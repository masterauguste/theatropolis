package webui

import (
	"fmt"
	"regexp"
	"strings"
)

var (
	deploymentAgentIDPattern = regexp.MustCompile(`\bagt_[A-Za-z0-9_-]{8,}\b`)
	quotedAgentPattern       = regexp.MustCompile(`Agent "([^"]+)"`)
	unavailableAddrPattern   = regexp.MustCompile(`^Proxy Node "([^"]+)" cannot reach Agent "([^"]+)" via ([^:]+): no routable address is available$`)
	deployPrefixedPattern    = regexp.MustCompile(`^(verify reverse tunnels on|deploy|sample entrance traffic on|retire old listener on|prepare old listener retirement on|confirm|record|inspect latest deployment for|inspect rollback deployment for|inspect interrupted deployment for|compiled configuration for) Agent "([^"]+)"([^:]*): (.+)$`)
	timeoutAgentPattern      = regexp.MustCompile(`^timed out waiting for Agent "([^"]+)" deployment$`)
)

func (h *Handler) localizeProxyDeployment(locale string, view *proxyDeploymentView) {
	if view == nil {
		return
	}
	view.Label = localizedText(locale, view.Label)
	view.Error = h.formatProxyDeploymentError(locale, view.Error)
	for index := range view.Agents {
		view.Agents[index].Status = localizedText(locale, view.Agents[index].Status)
	}
}

func (h *Handler) replaceAgentIDsWithNames(text string) string {
	if text == "" {
		return ""
	}
	text = quotedAgentPattern.ReplaceAllStringFunc(text, func(match string) string {
		sub := quotedAgentPattern.FindStringSubmatch(match)
		if len(sub) != 2 {
			return match
		}
		return fmt.Sprintf("Agent %q", h.agentDisplayName(sub[1]))
	})
	return deploymentAgentIDPattern.ReplaceAllStringFunc(text, func(agentID string) string {
		return h.agentDisplayName(agentID)
	})
}

// formatProxyDeploymentError rewrites raw internal Agent IDs in deployment
// diagnostics to human-readable server display names (aliases) and localizes
// known deployment failure/rollback messages into Simplified Chinese.
func (h *Handler) formatProxyDeploymentError(locale, raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	zh := normalizeLocale(locale) == localeSimplifiedChinese
	if !zh {
		return h.replaceAgentIDsWithNames(raw)
	}

	// Preserve full multi-clause messages that have a dedicated single translation.
	if translated, ok := h.translateWholeDeploymentMessageZH(raw); ok {
		return translated
	}

	parts := strings.Split(raw, "; ")
	translated := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		translated = append(translated, h.translateDeploymentClauseZH(part))
	}
	return strings.Join(translated, "；")
}

func (h *Handler) translateWholeDeploymentMessageZH(raw string) (string, bool) {
	switch {
	case raw == "Saved topology differs from the running configuration. It remains pending across Master restarts; check the affected Servers and deployment details.":
		return "已保存的拓扑与当前运行配置不同，主控重启后仍会保持待部署状态；请检查受影响的服务器与部署详情。", true
	case raw == "Interrupted topology rollback is waiting for the affected Agents":
		return "中断的拓扑回滚正在等待受影响的服务器上线。", true
	case raw == "Interrupted topology deployment was cleared; the saved topology will be retried":
		return "已清理中断的拓扑部署事务，将重试已保存的拓扑。", true
	case strings.HasPrefix(raw, "Topology saved; deployment is waiting for "):
		rawList := strings.TrimPrefix(raw, "Topology saved; deployment is waiting for ")
		items := strings.Split(rawList, ",")
		names := make([]string, 0, len(items))
		for _, item := range items {
			id := strings.TrimSpace(item)
			if id != "" {
				names = append(names, h.agentDisplayName(id))
			}
		}
		return "拓扑已保存，正在等待以下服务器就绪：" + strings.Join(names, "、"), true
	}
	return "", false
}

func (h *Handler) translateDeploymentClauseZH(clause string) string {
	if sub := deployPrefixedPattern.FindStringSubmatch(clause); len(sub) == 5 {
		action, agentID, tail, detail := sub[1], sub[2], strings.TrimSpace(sub[3]), sub[4]
		name := h.agentDisplayName(agentID)
		detailZH := h.translateDeploymentClauseZH(detail)
		switch action {
		case "verify reverse tunnels on":
			return fmt.Sprintf("验证服务器“%s”上的反向隧道失败：%s", name, detailZH)
		case "deploy":
			return fmt.Sprintf("向服务器“%s”下发配置失败：%s", name, detailZH)
		case "sample entrance traffic on":
			return fmt.Sprintf("部署前采集服务器“%s”入口流量失败：%s", name, detailZH)
		case "retire old listener on":
			return fmt.Sprintf("停止服务器“%s”上的旧监听器失败：%s", name, detailZH)
		case "prepare old listener retirement on":
			return fmt.Sprintf("准备停止服务器“%s”上的旧监听器失败：%s", name, detailZH)
		case "confirm":
			return fmt.Sprintf("提交拓扑前确认服务器“%s”配置失败：%s", name, detailZH)
		case "record":
			return fmt.Sprintf("记录服务器“%s”事务状态失败：%s", name, detailZH)
		case "compiled configuration for":
			return fmt.Sprintf("服务器“%s”的编译配置未通过安全策略校验：%s", name, detailZH)
		default:
			if tail != "" {
				return fmt.Sprintf("服务器“%s”部署检查失败：%s", name, detailZH)
			}
			return fmt.Sprintf("服务器“%s”操作失败：%s", name, detailZH)
		}
	}
	if sub := timeoutAgentPattern.FindStringSubmatch(clause); len(sub) == 2 {
		return fmt.Sprintf("等待服务器“%s”完成部署超时", h.agentDisplayName(sub[1]))
	}
	if sub := unavailableAddrPattern.FindStringSubmatch(clause); len(sub) == 4 {
		return fmt.Sprintf("代理节点“%s”无法通过 %s 访问服务器“%s”：没有可用的路由地址", sub[1], sub[3], h.agentDisplayName(sub[2]))
	}
	if strings.HasPrefix(clause, "rollback incomplete: ") {
		return "回滚未完全完成：" + h.replaceAgentIDsWithNames(strings.TrimPrefix(clause, "rollback incomplete: "))
	}
	if strings.HasPrefix(clause, "restored transaction journal could not be removed: ") {
		return "无法清理已恢复的事务日志：" + h.replaceAgentIDsWithNames(strings.TrimPrefix(clause, "restored transaction journal could not be removed: "))
	}
	if strings.HasPrefix(clause, "Some applied-topology refreshes are pending: ") {
		return "部分已应用拓扑的地址刷新仍待完成：" + h.replaceAgentIDsWithNames(strings.TrimPrefix(clause, "Some applied-topology refreshes are pending: "))
	}
	if strings.HasPrefix(clause, "timed out waiting for Agent confirmation: ") {
		return "等待服务器确认配置超时：" + h.replaceAgentIDsWithNames(strings.TrimPrefix(clause, "timed out waiting for Agent confirmation: "))
	}
	if strings.HasPrefix(clause, "restore topology state: ") {
		return "撤销未生效拓扑变更失败：" + h.replaceAgentIDsWithNames(strings.TrimPrefix(clause, "restore topology state: "))
	}

	switch clause {
	case "reverse WireGuard tunnel is not ready":
		return "反向 WireGuard 隧道未就绪"
	case "check parent UDP reachability":
		return "请检查上游服务器 UDP 连通性"
	case "reverse tunnel active profile is unavailable":
		return "反向隧道当前生效配置不可用"
	case "reverse tunnel profile changed":
		return "验证期间反向隧道配置发生变化"
	case "reverse tunnel verification unavailable":
		return "反向隧道验证服务不可用"
	case "all changed Agents were restored":
		return "已恢复所有受影响服务器的运行配置"
	case "unapplied changes were reverted", "candidate topology was restored":
		return "已自动撤销本次未生效的拓扑变更"
	case "desired topology changed during deployment":
		return "部署期间期望拓扑发生变化"
	case "recovering an interrupted topology transaction":
		return "正在恢复上次中断的拓扑部署事务"
	case "Agent rejected the candidate":
		return "服务器拒绝了候选配置"
	}
	return h.replaceAgentIDsWithNames(localizedText(localeSimplifiedChinese, clause))
}
