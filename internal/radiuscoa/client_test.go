package radiuscoa

import "testing"

func TestMakePacketIncludesOnlyBoundSessionIdentity(t *testing.T) {
	packet := makePacket([]byte("secret"), Attributes{AcctSessionID: "abc", AcctUniqueID: "unique"})
	if packet[0] != 40 || len(packet) != 20+5+8+18 {
		t.Fatalf("packet code/length = %d/%d", packet[0], len(packet))
	}
	if string(packet[22:25]) != "abc" || string(packet[27:33]) != "unique" {
		t.Fatalf("packet attributes malformed: %x", packet)
	}
	if packet[33] != 80 || packet[34] != 18 {
		t.Fatalf("message-authenticator missing: %x", packet)
	}
}

func TestMakePacketRejectsNoIdentityAtClientBoundary(t *testing.T) {
	if err := (Client{}).Disconnect(t.Context(), "127.0.0.1:3799", []byte("secret"), Attributes{}); err == nil {
		t.Fatal("missing identity accepted")
	}
}
