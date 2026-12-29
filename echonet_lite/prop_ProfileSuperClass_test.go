package echonet_lite

import (
	"fmt"
	"testing"
)

// TestInstallationLocationAliasTranslations_KeysMatchAliases は、翻訳のキーがエイリアスのキーと
// 過不足なく一致することを確認する。range 中の map 追加による不定な結果を検出するため複数回実行する。
func TestInstallationLocationAliasTranslations_KeysMatchAliases(t *testing.T) {
	aliases := InstallationLocationAliases()

	for range 10 {
		ja := InstallationLocationAliasTranslations()["ja"]
		if len(ja) != len(aliases) {
			t.Fatalf("翻訳の件数 = %d, want %d", len(ja), len(aliases))
		}
		for key := range aliases {
			if _, ok := ja[key]; !ok {
				t.Errorf("エイリアス %q の翻訳がない", key)
			}
		}
	}
}

func TestInstallationLocationAliasTranslations_Values(t *testing.T) {
	ja := InstallationLocationAliasTranslations()["ja"]

	want := map[string]string{
		"living":       "リビング",
		"balcony":      "バルコニー",
		"unspecified":  "未指定",
		"undetermined": "未定",
	}
	for i := 1; i <= 7; i++ {
		want[fmt.Sprintf("living%d", i)] = fmt.Sprintf("リビング %d", i)
		want[fmt.Sprintf("balcony%d", i)] = fmt.Sprintf("バルコニー %d", i)
	}
	for key, value := range want {
		if got := ja[key]; got != value {
			t.Errorf("ja[%q] = %q, want %q", key, got, value)
		}
	}
}
