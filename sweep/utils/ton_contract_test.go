package utils

import (
	"encoding/json"
	"node/global/constant"
	"node/model"
	"os"
	"testing"
)

func TestTonCanonicalContractKey(t *testing.T) {
	eq := "EQCxE6mUtQJKFnGfaROTKOt1lZbDiiX1kCixRv7Nw2Id_sDs"
	raw := "0:b113a994b5024a16719f69139328eb759596c38a25f59028b146fecdc3621dfe"

	a := tonCanonicalContractKey(eq)
	b := tonCanonicalContractKey(raw)
	if a == "" || a != b {
		t.Fatalf("canonical mismatch: %q %q", a, b)
	}

	key, ok := normalizeContractKey(constant.TON_MAINNET, eq, false)
	if !ok || key != a {
		t.Fatalf("normalize: ok=%v key=%q", ok, key)
	}
	native, ok := normalizeContractKey(constant.TON_MAINNET, "", true)
	if !ok || native != "" {
		t.Fatalf("native key: ok=%v key=%q", ok, native)
	}
}

func TestGetContractInfoTonUSDT(t *testing.T) {
	f, err := os.Open("../../json/ChainList.json")
	if err != nil {
		t.Skip(err)
	}
	defer f.Close()
	if err := json.NewDecoder(f).Decode(&model.ChainList); err != nil {
		t.Fatal(err)
	}
	RebuildContractIndex()

	ok, symbol, _, decimals := GetContractInfo(constant.TON_MAINNET, "0:B113A994B5024A16719F69139328EB759596C38A25F59028B146FECDC3621DFE")
	if !ok || symbol != constant.USDT || decimals != 6 {
		t.Fatalf("GetContractInfo USDT: ok=%v symbol=%s decimals=%d", ok, symbol, decimals)
	}
}
