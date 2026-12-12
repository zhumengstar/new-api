package setting

import (
	"testing"
)

func TestCheckSensitiveGroups(t *testing.T) {
	CheckSensitiveEnabled = true
	CheckSensitiveOnPromptEnabled = true

	// 1. 空配置测试：未选择任何分组时，应不检测任何分组
	CheckSensitiveGroupsFromString("")
	if ShouldCheckPromptSensitiveForGroup("default") {
		t.Errorf("expected false for default when groups empty, got true")
	}

	// 2. 指定分组测试
	CheckSensitiveGroupsFromString(`["default", "vip", "Gemini组"]`)
	if !ShouldCheckPromptSensitiveForGroup("default") {
		t.Errorf("expected true for default, got false")
	}
	if !ShouldCheckPromptSensitiveForGroup("vip") {
		t.Errorf("expected true for vip, got false")
	}
	if !ShouldCheckPromptSensitiveForGroup("Gemini组") {
		t.Errorf("expected true for Gemini组, got false")
	}
	if ShouldCheckPromptSensitiveForGroup("cc opus4.6按量") {
		t.Errorf("expected false for unselected group 'cc opus4.6按量', got true")
	}
	if ShouldCheckPromptSensitiveForGroup("random_group") {
		t.Errorf("expected false for 'random_group', got true")
	}

	// 3. 多入参匹配测试（UsingGroup, TokenGroup, UserGroup 只要有一个命中就检测）
	if !ShouldCheckPromptSensitiveForGroup("other", "default", "none") {
		t.Errorf("expected true when TokenGroup is default, got false")
	}

	// 4. 通配符测试
	CheckSensitiveGroupsFromString(`["*"]`)
	if !ShouldCheckPromptSensitiveForGroup("anything") {
		t.Errorf("expected true when wildcard * is present")
	}

	// 5. 逗号分隔 fallback 解析
	CheckSensitiveGroupsFromString("groupA, groupB")
	if !ShouldCheckPromptSensitiveForGroup("groupA") {
		t.Errorf("expected true for groupA")
	}
	if !ShouldCheckPromptSensitiveForGroup("groupB") {
		t.Errorf("expected true for groupB")
	}
	if ShouldCheckPromptSensitiveForGroup("groupC") {
		t.Errorf("expected false for groupC")
	}

	// 6. 全局开关禁用测试
	CheckSensitiveEnabled = false
	if ShouldCheckPromptSensitiveForGroup("groupA") {
		t.Errorf("expected false when CheckSensitiveEnabled is false")
	}
	CheckSensitiveEnabled = true
	CheckSensitiveOnPromptEnabled = false
	if ShouldCheckPromptSensitiveForGroup("groupA") {
		t.Errorf("expected false when CheckSensitiveOnPromptEnabled is false")
	}

	// 恢复状态
	CheckSensitiveOnPromptEnabled = true
	CheckSensitiveGroups = []string{}
}
