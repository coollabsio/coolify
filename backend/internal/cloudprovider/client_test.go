package cloudprovider

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"

	"app/internal/apiwrite"
	"app/internal/outbound"
)

// A provider bills each order, so an order with an unknown outcome is sent once. PHP repeats it for DigitalOcean
// and Vultr, so the PHP comparison cannot cover this.
func TestOrderIsRepeatedOnlyAfterARejection(t *testing.T) {
	providers := map[string]func(*outbound.Client) error{
		"hetzner": func(c *outbound.Client) error {
			_, err := NewHetzner(c, "x").CreateServer(t.Context(), apiwrite.M("name", "a"))
			return err
		},
		"digitalocean": func(c *outbound.Client) error {
			_, err := NewDigitalOcean(c, "x").CreateDroplet(t.Context(), apiwrite.M("name", "a"))
			return err
		},
		"vultr": func(c *outbound.Client) error {
			_, err := NewVultr(c, "x").CreateInstance(t.Context(), apiwrite.M("label", "a"))
			return err
		},
	}
	for name, create := range providers {
		for _, status := range []int{0, 500, 502, 504, 409} {
			t.Run(name+" "+strconv.Itoa(status), func(t *testing.T) {
				var count atomic.Int32
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					count.Add(1)
					if status == 0 {
						panic(http.ErrAbortHandler) // The connection is lost after the order arrived.
					}
					w.WriteHeader(status)
				}))
				defer server.Close()
				t.Setenv("APP_ENV", "testing")
				t.Setenv("COOLIFY_OUTBOUND_FIXTURE", server.URL)
				if err := create(outbound.New(nil, false)); err == nil {
					t.Fatal("the failure is not reported")
				}
				want := 1
				if status == 409 && name != "hetzner" {
					want = 3
				}
				if orders := int(count.Load()); orders != want {
					t.Fatalf("%d orders, want %d", orders, want)
				}
			})
		}
	}
}
