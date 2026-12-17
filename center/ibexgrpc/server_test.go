package ibexgrpc

import "testing"

func TestResolveAddressesDefaultsToLegacyPortAndLoopbackBridge(t *testing.T) {
	grpcListen, bridgeListen, err := ResolveAddresses("0.0.0.0:20090", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if grpcListen != "0.0.0.0:20090" {
		t.Fatalf("gRPC listener=%q, want 0.0.0.0:20090", grpcListen)
	}
	if bridgeListen != "127.0.0.1:20091" {
		t.Fatalf("bridge listener=%q, want 127.0.0.1:20091", bridgeListen)
	}
}

func TestResolveAddressesRejectsPublicBridge(t *testing.T) {
	if _, _, err := ResolveAddresses("0.0.0.0:20090", "", "0.0.0.0:20091"); err == nil {
		t.Fatal("expected public bridge listener to be rejected")
	}
}

func TestResolveAddressesRejectsSamePort(t *testing.T) {
	if _, _, err := ResolveAddresses("0.0.0.0:20090", "", "127.0.0.1:20090"); err == nil {
		t.Fatal("expected bridge listener on the gRPC port to be rejected")
	}
}
