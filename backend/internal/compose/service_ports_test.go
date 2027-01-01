package compose

import "testing"

func TestServiceSavesPublishedPortFirst(t *testing.T) {
	service := &Service{Resource: Resource{
		UUID: "porttest", Name: "probe", Server: &Server{IP: "10.0.0.1"}, Network: "coolify", Generator: RandomGenerator{},
		ComposeRaw: `services:
  web:
    image: nginx:alpine
    ports:
      - "18081:81"
      - target: 82
        published: "18082"
      - target: 53
        published: 1053
        protocol: udp
      - target: 80
`,
	}}
	if _, err := ParseService(service); err != nil {
		t.Fatal(err)
	}
	if got := *service.Parts[0].Ports; got != "18081:81,18082:82,1053:53/udp,80" {
		t.Errorf("saved ports %q", got)
	}
}
