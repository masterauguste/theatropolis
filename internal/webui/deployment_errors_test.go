package webui

import (
	"strings"
	"testing"
)

func TestFormatProxyDeploymentErrorUsesAliasesAndLocalizesChinese(t *testing.T) {
	t.Parallel()

	fixture := newWebFixture(t)
	h := fixture.handler.(*Handler)
	enrollAgent(t, fixture.registry, "agt_c-fwcxkNUstmAq6qkJ6RJ4wm")
	if err := fixture.registry.RenameDisplayName("agt_c-fwcxkNUstmAq6qkJ6RJ4wm", "Misaka BER"); err != nil {
		t.Fatal(err)
	}
	enrollAgent(t, fixture.registry, "agt_b1G50w8a2EyGBzSmkeVn6LvO")
	if err := fixture.registry.RenameDisplayName("agt_b1G50w8a2EyGBzSmkeVn6LvO", "Rubentus Home"); err != nil {
		t.Fatal(err)
	}

	raw := `verify reverse tunnels on Agent "agt_c-fwcxkNUstmAq6qkJ6RJ4wm": reverse WireGuard tunnel is not ready; check parent UDP reachability; all changed Agents were restored; unapplied changes were reverted`

	en := h.formatProxyDeploymentError(localeEnglish, raw)
	if strings.Contains(en, "agt_c-fwcxkNUstmAq6qkJ6RJ4wm") || !strings.Contains(en, `"Misaka BER"`) {
		t.Fatalf("English formatted error did not replace Agent ID with alias: %q", en)
	}

	zh := h.formatProxyDeploymentError(localeSimplifiedChinese, raw)
	if strings.Contains(zh, "agt_c-fwcxkNUstmAq6qkJ6RJ4wm") {
		t.Fatalf("Chinese formatted error leaked raw Agent ID: %q", zh)
	}
	for _, want := range []string{
		"验证服务器“Misaka BER”上的反向隧道失败",
		"反向 WireGuard 隧道未就绪",
		"请检查上游服务器 UDP 连通性",
		"已恢复所有受影响服务器的运行配置",
		"已自动撤销本次未生效的拓扑变更",
	} {
		if !strings.Contains(zh, want) {
			t.Errorf("Chinese formatted error %q missing %q", zh, want)
		}
	}

	waitingRaw := "Topology saved; deployment is waiting for agt_c-fwcxkNUstmAq6qkJ6RJ4wm, agt_b1G50w8a2EyGBzSmkeVn6LvO"
	waitingZH := h.formatProxyDeploymentError(localeSimplifiedChinese, waitingRaw)
	if waitingZH != "拓扑已保存，正在等待以下服务器就绪：Misaka BER、Rubentus Home" {
		t.Fatalf("Chinese waiting error = %q", waitingZH)
	}
	waitingEN := h.formatProxyDeploymentError(localeEnglish, waitingRaw)
	if waitingEN != "Topology saved; deployment is waiting for Misaka BER, Rubentus Home" {
		t.Fatalf("English waiting error = %q", waitingEN)
	}
}
