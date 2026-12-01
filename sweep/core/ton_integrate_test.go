package core

import "testing"

func TestTonCanonicalAndHash(t *testing.T) {
	uq := "UQBz0t2G7kGAOG63surT7KoJ28ha7fSriBX63N55ZMZCi_7l"
	eq := "EQBz0t2G7kGAOG63surT7KoJ28ha7fSriBX63N55ZMZCi6Mg"
	raw := "0:73d2dd86ee4180386eb7b2ead3ecaa09dbc85aedf4ab8815fadcde7964c6428b"

	a, b, c := tonCanonicalAddr(uq), tonCanonicalAddr(eq), tonCanonicalAddr(raw)
	if a == "" || a != b || a != c {
		t.Fatalf("canonical mismatch: %q %q %q", a, b, c)
	}
	if !tonAddrEqualSweep(uq, eq) || !tonAddrEqualSweep(eq, raw) {
		t.Fatal("addr equal failed")
	}

	const hexHash = "ce727a6282114374362792a8edc29ca5fbcce00e0673ce222357d4e20864437a"
	const b64Hash = "znJ6YoIRQ3Q2J5Ko7cKcpfvM4A4Gc84iI1fU4ghkQ3o="
	if got := tonPreferHashHex(hexHash, b64Hash); got != hexHash {
		t.Fatalf("prefer hex: %q", got)
	}
	if got := tonPreferHashHex(b64Hash, b64Hash); got != hexHash {
		t.Fatalf("decode b64: %q", got)
	}
}

func TestTonSweepMsgLegSkipsExternalAndBounce(t *testing.T) {
	src := "0:079679B81C9D3F394B69A6829C798C296CA2EE6771FC15B6F72F365D661308C8"
	dst := "0:73D2DD86EE4180386EB7B2EAD3ECAA09DBC85AEDF4AB8815FADCDE7964C6428B"
	val := "1000"
	bounced := true
	empty := ""

	if _, _, _, ok := tonSweepMsgLeg(tonCenterV3SweepMsg{
		Source: &src, Destination: &dst, Value: &val, Bounced: &bounced,
	}, nil, 9); ok {
		t.Fatal("bounced should skip")
	}
	if _, _, _, ok := tonSweepMsgLeg(tonCenterV3SweepMsg{
		Source: &empty, Destination: &dst, Value: &val,
	}, nil, 9); ok {
		t.Fatal("external should skip")
	}
	from, to, amount, ok := tonSweepMsgLeg(tonCenterV3SweepMsg{
		Source: &src, Destination: &dst, Value: &val,
	}, nil, 9)
	if !ok || from == "" || to == "" || amount == "" {
		t.Fatalf("expected leg, got ok=%v from=%q to=%q amount=%q", ok, from, to, amount)
	}
}
