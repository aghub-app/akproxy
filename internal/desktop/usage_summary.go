package desktop

import (
	"context"
	"fmt"
	"strings"

	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	"golang.org/x/sync/errgroup"
)

// SubscriptionUsageEntry pairs one saved subscription account with its live usage reading.
type SubscriptionUsageEntry struct {
	Service string       `json:"service"`
	Name    string       `json:"name"`
	Label   string       `json:"label"`
	Usage   AccountUsage `json:"usage"`
}

func ResolveSubscriptionFilter(raw string) (string, string, bool) {
	service, ok := defaultRegistry.resolve(raw)
	if service == nil {
		return "", "", ok
	}
	return service.id, service.name, true
}

func (registry *Registry) resolve(raw string) (*subscription, bool) {
	key := strings.ToLower(strings.TrimSpace(raw))
	service := registry.aliases[key]
	return service, key == "" || service != nil
}

// FetchAllSubscriptionUsage queries live session-limit usage across all saved
// subscription accounts (or one service when filter is non-empty) concurrently.
func FetchAllSubscriptionUsage(ctx context.Context, paths Paths, filter string) ([]SubscriptionUsageEntry, error) {
	return fetchAllSubscriptionUsage(ctx, &Runtime{paths: paths}, filter)
}

// AllSubscriptionUsage queries live session-limit usage across all saved
// subscription accounts managed by this desktop runtime.
func (r *Runtime) AllSubscriptionUsage(ctx context.Context) ([]SubscriptionUsageEntry, error) {
	return fetchAllSubscriptionUsage(ctx, r, "")
}

func fetchAllSubscriptionUsage(ctx context.Context, rt *Runtime, filter string) ([]SubscriptionUsageEntry, error) {
	target, ok := rt.subscriptions().resolve(filter)
	if !ok {
		provider := strings.TrimSpace(filter)
		return nil, NewAppError(ErrCodeUnsupportedProvider, fmt.Sprintf("不支持的订阅服务: %s", provider), "", map[string]string{"provider": provider})
	}
	return rt.usage(ctx, target)
}

func (r *Runtime) AccountUsage(page string) ([]AccountUsage, error) {
	target := r.subscriptions().byID[page]
	if target == nil || target.accountMeter == nil && target.keyMeter == nil {
		return []AccountUsage{}, nil
	}
	entries, err := r.usage(context.Background(), target)
	if err != nil {
		return nil, err
	}
	out := make([]AccountUsage, len(entries))
	for index, entry := range entries {
		out[index] = entry.Usage
	}
	return out, nil
}

func (r *Runtime) usage(ctx context.Context, target *subscription) ([]SubscriptionUsageEntry, error) {
	var accounts []*coreauth.Auth
	var sources []apiSourceRecord
	var err error
	if target == nil || target.accountMeter != nil {
		accounts, err = r.accountRecords()
		if err != nil {
			return nil, err
		}
	}
	if target == nil || target.keyMeter != nil {
		sources, err = r.sourceRecords()
		if err != nil {
			return nil, err
		}
	}
	type job struct {
		service   *subscription
		id, label string
		run       func(context.Context) (AccountUsage, error)
	}
	var jobs []job
	registry := r.subscriptions()
	for _, service := range registry.ordered {
		if target != nil && target != service {
			continue
		}
		if service.keyMeter != nil {
			for _, source := range sources {
				if source.Page == service.id {
					jobs = append(jobs, job{service, source.ID, MaskAPIKey(source.APIKey), func(ctx context.Context) (AccountUsage, error) {
						return service.keyMeter.KeyUsage(ctx, source.APIKey)
					}})
				}
			}
		} else if service.accountMeter != nil {
			for _, record := range accounts {
				if record != nil && registry.providers[record.Provider].service == service {
					jobs = append(jobs, job{service, record.ID, accountLabel(record), func(ctx context.Context) (AccountUsage, error) {
						return service.accountMeter.AccountUsage(ctx, record)
					}})
				}
			}
		}
	}
	// Share one transport across all providers and their concurrent subrequests.
	client := r.paths.OutboundClient(limitsTimeout)
	defer client.CloseIdleConnections()
	ctx = context.WithValue(ctx, limitsClientKey{}, client)
	out := make([]SubscriptionUsageEntry, len(jobs))
	var group errgroup.Group
	group.SetLimit(8)
	for index, task := range jobs {
		group.Go(func() error {
			jobCtx, cancel := context.WithTimeout(ctx, limitsTimeout)
			defer cancel()
			usage, fetchErr := task.run(jobCtx)
			usage.ID = task.id
			if usage.Windows == nil {
				usage.Windows = []UsageWindow{}
			}
			if fetchErr != nil {
				usage.Error = fetchErr.Error()
				usage.ErrorDetail = ClassifyError(fetchErr)
			}
			out[index] = SubscriptionUsageEntry{Service: task.service.id, Name: task.service.name, Label: task.label, Usage: usage}
			return nil
		})
	}
	return out, group.Wait()
}
