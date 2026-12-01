package service

import (
	"context"
	"node/global/constant"
	"os"
	"testing"

	sweepUtils "node/sweep/utils"
)

func TestTonHashToHex(t *testing.T) {
	const hexHash = "ce727a6282114374362792a8edc29ca5fbcce00e0673ce222357d4e20864437a"
	const b64Hash = "znJ6YoIRQ3Q2J5Ko7cKcpfvM4A4Gc84iI1fU4ghkQ3o="

	got, ok := tonHashToHex(hexHash)
	if !ok || got != hexHash {
		t.Fatalf("hex: got %q ok=%v", got, ok)
	}
	got, ok = tonHashToHex("0x" + hexHash)
	if !ok || got != hexHash {
		t.Fatalf("0x hex: got %q ok=%v", got, ok)
	}
	got, ok = tonHashToHex(b64Hash)
	if !ok || got != hexHash {
		t.Fatalf("base64: got %q ok=%v want %q", got, ok, hexHash)
	}
	if _, ok := tonHashToHex("not-a-hash"); ok {
		t.Fatal("expected invalid hash to fail")
	}
}

func TestTonPreferHashHex(t *testing.T) {
	const hexHash = "ce727a6282114374362792a8edc29ca5fbcce00e0673ce222357d4e20864437a"
	const b64Hash = "znJ6YoIRQ3Q2J5Ko7cKcpfvM4A4Gc84iI1fU4ghkQ3o="

	if got := tonPreferHashHex(hexHash, b64Hash); got != hexHash {
		t.Fatalf("prefer request hex: got %q", got)
	}
	if got := tonPreferHashHex(b64Hash, b64Hash); got != hexHash {
		t.Fatalf("prefer decode b64: got %q", got)
	}
}

func TestTonV3TxSuccessful(t *testing.T) {
	ok := tonCenterV3Tx{Description: tonCenterV3Desc{Aborted: false}}
	if !tonV3TxSuccessful(ok) {
		t.Fatal("plain tx should succeed")
	}
	aborted := tonCenterV3Tx{Description: tonCenterV3Desc{Aborted: true}}
	if tonV3TxSuccessful(aborted) {
		t.Fatal("aborted tx should fail")
	}
	failedCompute := tonCenterV3Tx{Description: tonCenterV3Desc{
		ComputePh: &tonCenterV3Phase{Skipped: false, Success: false},
	}}
	if tonV3TxSuccessful(failedCompute) {
		t.Fatal("failed compute should fail")
	}
}

func TestTonV3MsgToTransfer(t *testing.T) {
	src := "0:079679B81C9D3F394B69A6829C798C296CA2EE6771FC15B6F72F365D661308C8"
	dst := "0:73D2DD86EE4180386EB7B2EAD3ECAA09DBC85AEDF4AB8815FADCDE7964C6428B"
	val := "6965224520"
	book := map[string]tonCenterV3Addr{
		src: {UserFriendly: "UQAHlnm4HJ0_OUtppoKceYwpbKLuZ3H8Fbb3LzZdZhMIyIlA"},
		dst: {UserFriendly: "UQBz0t2G7kGAOG63surT7KoJ28ha7fSriBX63N55ZMZCi_7l"},
	}
	leg, ok := tonV3MsgToTransfer(constant.TON_MAINNET, "abc", constant.TON, 9, 1_751_210_286_000, tonCenterV3Msg{
		Source: &src, Destination: &dst, Value: &val,
	}, book)
	if !ok {
		t.Fatal("expected transfer leg")
	}
	if leg.FromAddress != book[src].UserFriendly || leg.ToAddress != book[dst].UserFriendly {
		t.Fatalf("addresses: from=%s to=%s", leg.FromAddress, leg.ToAddress)
	}
	if leg.Token != constant.TON || leg.Amount == "" || leg.Amount == "0" {
		t.Fatalf("amount/token: %+v", leg)
	}

	bounced := true
	if _, ok := tonV3MsgToTransfer(constant.TON_MAINNET, "abc", constant.TON, 9, 0, tonCenterV3Msg{
		Source: &src, Destination: &dst, Value: &val, Bounced: &bounced,
	}, book); ok {
		t.Fatal("bounced msg should be skipped")
	}

	ext := ""
	if _, ok := tonV3MsgToTransfer(constant.TON_MAINNET, "abc", constant.TON, 9, 0, tonCenterV3Msg{
		Source: &ext, Destination: &dst, Value: &val,
	}, book); ok {
		t.Fatal("external inbound should be skipped")
	}
}

func TestDecodeTonTxByHashLive(t *testing.T) {
	if os.Getenv("TON_LIVE_TEST") == "" {
		t.Skip("set TON_LIVE_TEST=1 to hit toncenter")
	}
	const hexHash = "ce727a6282114374362792a8edc29ca5fbcce00e0673ce222357d4e20864437a"
	n := &NService{}
	legs, err := n.decodeTonTxByHash(context.Background(), constant.TON_MAINNET, hexHash)
	if err != nil {
		t.Fatal(err)
	}
	if len(legs) == 0 {
		t.Fatal("expected at least one native transfer leg")
	}
	if legs[0].Token != constant.TON || legs[0].ToAddress == "" || legs[0].Amount == "" {
		t.Fatalf("unexpected leg: %+v", legs[0])
	}
	t.Logf("leg: from=%s to=%s amount=%s hash=%s", legs[0].FromAddress, legs[0].ToAddress, legs[0].Amount, legs[0].Hash)
}

func TestDecodeTonJettonByHashLive(t *testing.T) {
	if os.Getenv("TON_LIVE_TEST") == "" {
		t.Skip("set TON_LIVE_TEST=1 to hit toncenter")
	}
	if err := UpdateChainListFromFile(); err != nil {
		t.Fatal(err)
	}
	sweepUtils.RebuildContractIndex()

	// Known USDT jetton transfer hash (hex).
	const hexHash = "8d458160318635c6f0d13f49e9f36c0b60f487f5f22973f9c488892da4427564"
	n := &NService{}
	legs, err := n.decodeTonTxByHash(context.Background(), constant.TON_MAINNET, hexHash)
	if err != nil {
		t.Fatal(err)
	}
	foundUSDT := false
	for _, leg := range legs {
		t.Logf("leg: token=%s from=%s to=%s amount=%s", leg.Token, leg.FromAddress, leg.ToAddress, leg.Amount)
		if leg.Token == constant.USDT && leg.Amount != "" && leg.ToAddress != "" {
			foundUSDT = true
		}
	}
	if !foundUSDT {
		t.Fatalf("expected USDT jetton leg, got %+v", legs)
	}
}
