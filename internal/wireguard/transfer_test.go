package wireguard

import "testing"

func TestTransferCountersIgnoreOtherUAPIFieldsAndMalformedNumbers(t *testing.T) {
	rx, tx := TransferCounters("private_key=secret\nrx_bytes=4096\ntx_bytes=128\npublic_key=peer2\nrx_bytes=64\ntx_bytes=256\nrx_bytes=-1\nrx_bytes=18446744073709551616\n")
	if rx != 4160 || tx != 384 {
		t.Fatal(rx, tx)
	}
}
