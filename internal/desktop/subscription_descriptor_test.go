package desktop

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"testing"
)

var updateSubscriptions = flag.Bool("update-subscriptions", false, "regenerate the public TypeScript subscription descriptor")

func TestSubscriptionDescriptor(t *testing.T) {
	const path = "../../frontend/src/lib/subscriptions.generated.ts"
	var output bytes.Buffer
	output.WriteString("export const subscriptionDescriptors = [\n")
	for order, service := range defaultRegistry.ordered {
		row, err := json.Marshal(struct {
			ID              string   `json:"id"`
			Order           int      `json:"order"`
			Name            string   `json:"name"`
			AuthKind        string   `json:"authKind"`
			SupportsUsage   bool     `json:"supportsUsage"`
			Sites           []string `json:"sites"`
			ProviderAliases []string `json:"providerAliases"`
			DeviceEvent     string   `json:"deviceEvent"`
		}{service.id, order, service.name, service.kind, service.accountMeter != nil || service.keyMeter != nil,
			append([]string{}, service.sites...), append([]string{}, service.providers...), service.event})
		if err != nil {
			t.Fatal(err)
		}
		output.WriteString("  ")
		output.Write(row)
		output.WriteString(",\n")
	}
	output.WriteString("] as const;\n")
	if *updateSubscriptions {
		if err := os.WriteFile(path, output.Bytes(), 0644); err != nil {
			t.Fatal(err)
		}
	}
	checkedIn, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(bytes.ReplaceAll(checkedIn, []byte("\r\n"), []byte("\n")), output.Bytes()) {
		t.Fatalf("%s out of date (%v); run go test ./internal/desktop -run '^TestSubscriptionDescriptor$' -update-subscriptions", path, err)
	}
}
