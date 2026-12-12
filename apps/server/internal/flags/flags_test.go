package flags

import (
	"strings"
	"testing"
)

// TestGenerateUniqueness 测试动态 Flag 生成的唯一性：不同调用之间不碰撞
func TestGenerateUniqueness(t *testing.T) {
	const iterations = 200
	seen := make(map[string]struct{}, iterations)

	for i := 0; i < iterations; i++ {
		flag, err := Generate()
		if err != nil {
			t.Fatalf("Generate() 第 %d 次失败: %v", i+1, err)
		}

		if _, exists := seen[flag]; exists {
			t.Fatalf("Generate() 产生重复 flag: %q (第 %d 次)", flag, i+1)
		}
		seen[flag] = struct{}{}

		// 验证格式：flag{32位十六进制}
		if !strings.HasPrefix(flag, "flag{") || !strings.HasSuffix(flag, "}") {
			t.Errorf("Generate() flag 格式错误: %q，期望 flag{...} 格式", flag)
		}

		inner := strings.TrimPrefix(strings.TrimSuffix(flag, "}"), "flag{")
		if len(inner) != 32 {
			t.Errorf("Generate() flag 内部长度错误: %d，期望 32 位十六进制", len(inner))
		}
	}
}

// TestNormalizeWhitespace 测试 Normalize 对首尾空白的处理策略
func TestNormalizeWhitespace(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{"无空白", "flag{abc123}", "flag{abc123}"},
		{"前导空白", "  flag{abc123}", "flag{abc123}"},
		{"尾随空白", "flag{abc123}  ", "flag{abc123}"},
		{"前后空白", "  flag{abc123}  ", "flag{abc123}"},
		{"制表符", "\tflag{abc123}\t", "flag{abc123}"},
		{"换行符", "\nflag{abc123}\n", "flag{abc123}"},
		{"混合空白", " \t\nflag{abc123}\n\t ", "flag{abc123}"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := Normalize(tt.input)
			if result != tt.expected {
				t.Errorf("Normalize(%q) = %q, 期望 %q", tt.input, result, tt.expected)
			}
		})
	}
}

func TestValidFormat(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  bool
	}{
		{name: "standard", input: "flag{abc123}", want: true},
		{name: "custom prefix", input: "LURE_2026{AbC-123}", want: true},
		{name: "copy paste whitespace", input: "  flag{abc123}\n", want: true},
		{name: "missing prefix", input: "{abc123}", want: false},
		{name: "missing body", input: "flag{}", want: false},
		{name: "embedded whitespace", input: "flag{abc 123}", want: false},
		{name: "nested braces", input: "flag{abc{123}}", want: false},
		{name: "unstructured", input: "abc123", want: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := ValidFormat(test.input); got != test.want {
				t.Fatalf("ValidFormat(%q) = %v, want %v", test.input, got, test.want)
			}
		})
	}
}

// TestNormalizeCaseSensitive 测试 Normalize 对大小写的实际策略（保留原样）
func TestNormalizeCaseSensitive(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"flag{ABC123}", "flag{ABC123}"},
		{"flag{abc123}", "flag{abc123}"},
		{"Flag{MixedCase}", "Flag{MixedCase}"},
		{"FLAG{UPPER}", "FLAG{UPPER}"},
	}

	for _, tt := range tests {
		result := Normalize(tt.input)
		if result != tt.expected {
			t.Errorf("Normalize(%q) = %q, 期望 %q (大小写应保持不变)", tt.input, result, tt.expected)
		}
	}
}

// TestHashStability 测试 Hash 对相同输入产生稳定输出
func TestHashStability(t *testing.T) {
	input := "flag{test123}"
	hash1 := Hash(input)
	hash2 := Hash(input)

	if hash1 != hash2 {
		t.Errorf("Hash(%q) 不稳定: 第一次 %q, 第二次 %q", input, hash1, hash2)
	}

	// 验证哈希值长度（SHA-256 hex 编码为 64 字符）
	if len(hash1) != 64 {
		t.Errorf("Hash(%q) 长度 = %d, 期望 64 (SHA-256 hex)", input, len(hash1))
	}
}

// TestHashNotPlaintext 测试哈希值不等于明文且不可逆
func TestHashNotPlaintext(t *testing.T) {
	plaintext := "flag{secret123}"
	hash := Hash(plaintext)

	// 哈希值绝不应等于明文
	if hash == plaintext {
		t.Errorf("Hash(%q) = %q, 哈希值不应等于明文", plaintext, hash)
	}

	// 哈希值不应包含明文内容
	if strings.Contains(hash, plaintext) {
		t.Errorf("Hash(%q) = %q, 哈希值不应包含明文", plaintext, hash)
	}

	// 哈希值应为十六进制
	for _, ch := range hash {
		if !((ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f')) {
			t.Errorf("Hash(%q) = %q, 包含非十六进制字符 %q", plaintext, hash, ch)
			break
		}
	}
}

// TestHashNormalizesInput 测试 Hash 会先 Normalize 输入
func TestHashNormalizesInput(t *testing.T) {
	tests := []struct {
		input1 string
		input2 string
	}{
		{"flag{abc}", "  flag{abc}"},
		{"flag{abc}", "flag{abc}  "},
		{"flag{abc}", "  flag{abc}  "},
		{"flag{abc}", "\tflag{abc}\n"},
	}

	for _, tt := range tests {
		hash1 := Hash(tt.input1)
		hash2 := Hash(tt.input2)
		if hash1 != hash2 {
			t.Errorf("Hash(%q) != Hash(%q), 期望相同 (应先 normalize)", tt.input1, tt.input2)
		}
	}
}

// TestHashDifferentInputs 测试不同输入产生不同哈希
func TestHashDifferentInputs(t *testing.T) {
	inputs := []string{
		"flag{abc123}",
		"flag{abc124}",
		"flag{ABC123}",
		"flag{abc}",
		"different",
	}

	hashes := make(map[string]string, len(inputs))
	for _, input := range inputs {
		hash := Hash(input)
		if prev, exists := hashes[hash]; exists {
			t.Errorf("Hash 碰撞: Hash(%q) == Hash(%q) = %q", input, prev, hash)
		}
		hashes[hash] = input
	}
}

// TestMatchesCorrectFlag 测试 Matches 对正确 flag 的校验
func TestMatchesCorrectFlag(t *testing.T) {
	plaintext := "flag{correct123}"
	storedHash := Hash(plaintext)

	// 准确匹配
	if !Matches(plaintext, storedHash) {
		t.Errorf("Matches(%q, stored) = false, 期望 true", plaintext)
	}

	// 带空白的输入应经过 normalize 后匹配
	if !Matches("  "+plaintext+"  ", storedHash) {
		t.Errorf("Matches(%q, stored) = false, 期望 true (应 normalize)", "  "+plaintext+"  ")
	}
}

// TestMatchesWrongFlag 测试 Matches 对错误 flag 的拒绝
func TestMatchesWrongFlag(t *testing.T) {
	storedHash := Hash("flag{correct}")

	wrongCandidates := []string{
		"flag{wrong}",
		"flag{CORRECT}", // 大小写敏感
		"flag{correc}",
		"flag{correct1}",
		"",
		"random",
	}

	for _, candidate := range wrongCandidates {
		if Matches(candidate, storedHash) {
			t.Errorf("Matches(%q, stored) = true, 期望 false", candidate)
		}
	}
}

// TestMatchesEmptyStoredHash 测试 Matches 对空存储哈希的处理
func TestMatchesEmptyStoredHash(t *testing.T) {
	if Matches("any_flag", "") {
		t.Error("Matches(any, empty_hash) = true, 期望 false")
	}
}

// TestMatchesCaseSensitive 测试 Matches 的大小写敏感性
func TestMatchesCaseSensitive(t *testing.T) {
	plaintext := "flag{AbC123}"
	storedHash := Hash(plaintext)

	// 准确匹配
	if !Matches(plaintext, storedHash) {
		t.Error("Matches 应匹配原始大小写")
	}

	// 不同大小写不匹配
	if Matches("flag{abc123}", storedHash) {
		t.Error("Matches 不应匹配不同大小写")
	}
	if Matches("flag{ABC123}", storedHash) {
		t.Error("Matches 不应匹配不同大小写")
	}
}

// TestStaticFlagBranch 测试静态 flag 的校验分支（用户手动设置）
func TestStaticFlagBranch(t *testing.T) {
	staticFlag := "LURE{static_challenge_flag}"
	storedHash := Hash(staticFlag)

	// 静态 flag 也应遵守相同的 normalize 和哈希逻辑
	if !Matches(staticFlag, storedHash) {
		t.Error("静态 flag 校验失败")
	}

	// 带空白的静态 flag
	if !Matches("  "+staticFlag+"  ", storedHash) {
		t.Error("静态 flag 带空白应 normalize 后匹配")
	}

	// 错误的静态 flag
	if Matches("LURE{wrong_flag}", storedHash) {
		t.Error("错误的静态 flag 不应匹配")
	}
}

// TestDynamicFlagBranch 测试动态 flag 的生成和校验流程
func TestDynamicFlagBranch(t *testing.T) {
	// 模拟动态 flag 生成和存储流程
	generated, err := Generate()
	if err != nil {
		t.Fatalf("Generate() 失败: %v", err)
	}

	storedHash := Hash(generated)

	// 生成的 flag 应能通过自己的哈希校验
	if !Matches(generated, storedHash) {
		t.Errorf("动态 flag %q 无法通过自己的哈希校验", generated)
	}

	// 其他 flag 不应匹配
	otherFlag, _ := Generate()
	if Matches(otherFlag, storedHash) {
		t.Error("其他动态 flag 不应匹配")
	}
}

// TestGenerateFormat 测试 Generate 生成的 flag 格式符合预期
func TestGenerateFormat(t *testing.T) {
	for i := 0; i < 50; i++ {
		flag, err := Generate()
		if err != nil {
			t.Fatalf("Generate() 失败: %v", err)
		}

		// 必须以 flag{ 开头
		if !strings.HasPrefix(flag, "flag{") {
			t.Errorf("Generate() = %q, 期望以 'flag{' 开头", flag)
		}

		// 必须以 } 结尾
		if !strings.HasSuffix(flag, "}") {
			t.Errorf("Generate() = %q, 期望以 '}' 结尾", flag)
		}

		// 提取内部十六进制部分
		inner := flag[5 : len(flag)-1]
		if len(inner) != 32 {
			t.Errorf("Generate() 内部长度 = %d, 期望 32", len(inner))
		}

		// 内部应全部为小写十六进制字符
		for _, ch := range inner {
			if !((ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f')) {
				t.Errorf("Generate() = %q, 内部包含非十六进制字符 %q", flag, ch)
				break
			}
		}
	}
}
