package quota

import (
	"errors"
	"testing"

	"golang.org/x/sys/unix"
)

func TestLinuxDeliveryAttributeNamespaceAndMissing(t *testing.T) {
	for _, client := range []Client{ClientCodex, ClientAntigravity} {
		t.Run(string(client), func(t *testing.T) {
			dir, err := unix.Open(t.TempDir(), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer unix.Close(dir)
			names := (&QuotaDeliveryGuard{client: client}).layout()
			assertMissing := func() {
				t.Helper()
				if _, present, err := names.binding(dir); present || err != nil {
					t.Fatalf("absent binding = present %v, %v", present, err)
				}
			}
			assertMissing()
			if err := resetDeliveryGuard(dir, client); err != nil {
				t.Fatalf("reset with no attribute: %v", err)
			}
			var st unix.Stat_t
			if err := unix.Fstat(dir, &st); err != nil {
				t.Fatal(err)
			}
			want := deliveryID(&st)
			if err := unix.Fsetxattr(dir, names.attr, want[:], unix.XATTR_CREATE); err != nil {
				t.Fatalf("create %s: %v", names.attr, err)
			}
			if got, present, err := names.binding(dir); got != want || !present || err != nil {
				t.Fatalf("binding = %v, present %v, %v, want %v", got, present, err, want)
			}
			if err := resetDeliveryGuard(dir, client); err != nil {
				t.Fatalf("reset with attribute: %v", err)
			}
			assertMissing()
		})
	}
}

func TestLinuxDeliveryAttributeUnsupported(t *testing.T) {
	dir, err := unix.Open(t.TempDir(), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(dir)
	// Linux returns EOPNOTSUPP for attribute names outside a supported namespace.
	names := deliveryLayout{attr: "agentdeck.quota-delivery-lock"}
	if _, err := unix.Fgetxattr(dir, names.attr, nil); !errors.Is(err, unix.EOPNOTSUPP) {
		t.Fatalf("unsupported namespace returned %v, want EOPNOTSUPP", err)
	}
	if _, present, err := names.binding(dir); present || !errors.Is(err, ErrQuotaDeliveryUnavailable) {
		t.Fatalf("unsupported binding = present %v, %v", present, err)
	}
}
