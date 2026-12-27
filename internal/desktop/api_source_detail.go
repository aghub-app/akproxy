package desktop

import (
	"errors"
	"net/url"
	"regexp"
	"strings"

	"golang.org/x/net/publicsuffix"
)

// APISourceDetail keeps the summary and model IDs from the same local snapshot.
type APISourceDetail struct {
	Source APISource `json:"source"`
	Models []string  `json:"models"`
	Doc    string    `json:"doc,omitempty"`
}

func (r *Runtime) APISourceDetail(id string) (APISourceDetail, error) {
	if strings.TrimSpace(id) == "" {
		return APISourceDetail{}, errors.New("没有指定来源")
	}
	r.sourcesMu.Lock()
	records, err := r.loadSourcesLocked()
	r.sourcesMu.Unlock()
	if err != nil {
		return APISourceDetail{}, err
	}
	i := findSourceIndex(records, id)
	if i < 0 || records[i].Page != pageCustom {
		return APISourceDetail{}, errors.New("来源不存在")
	}

	rec := records[i]
	detail := APISourceDetail{Source: rec.toDTO(), Models: make([]string, 0, len(rec.Models))}
	for _, model := range rec.Models {
		if name := rec.displayText(model); name != "" {
			detail.Models = append(detail.Models, name)
		}
	}
	detail.Source.ModelCount = len(detail.Models)
	if rec.TemplateID != "" && r.catalog != nil {
		if p, ok := r.catalog.CachedProvider(rec.TemplateID); ok && p.ID == rec.TemplateID {
			detail.Doc = rec.documentationURL(p.Doc)
		}
	}
	return detail, nil
}

// Even a model ID returned by an upstream could echo its credential or a URL.
func (rec apiSourceRecord) displayText(value string) string {
	if strings.Contains(value, "://") || (rec.APIKey != "" && strings.Contains(value, rec.APIKey)) {
		return ""
	}
	return strings.TrimSpace(value)
}

// Custom gateways sometimes put a token in the path. Keep only recognizable API paths.
var publicAPIPath = regexp.MustCompile(`(?i)^(/(api|paas|inference|openai|anthropic|compatible-mode|v[0-9]{1,2}(beta)?))*/?$`)

func (rec apiSourceRecord) displayBaseURL() string {
	u, err := url.Parse(strings.TrimSpace(rec.BaseURL))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || rec.displayText(u.Host) == "" {
		return ""
	}
	origin := u.Scheme + "://" + u.Host
	if !publicAPIPath.MatchString(u.Path) || rec.displayText(u.Path) != u.Path {
		return origin + "/…"
	}
	return origin + u.Path
}

func (rec apiSourceRecord) documentationURL(raw string) string {
	// Only accept plain HTTPS documentation links on the recorded provider's domain.
	doc, err := url.Parse(raw)
	if err != nil || doc.Scheme != "https" || doc.Hostname() == "" || doc.User != nil ||
		doc.Port() != "" || strings.ContainsAny(raw, "?#%\\") || rec.displayText(doc.Path) != doc.Path ||
		rec.displayText(doc.Host) == "" {
		return ""
	}
	base, err := url.Parse(rec.displayBaseURL())
	if err != nil || base.Hostname() == "" {
		return ""
	}
	host := strings.ToLower(base.Hostname())
	if _, icann := publicsuffix.PublicSuffix(host); !icann {
		return ""
	}
	domain, err := publicsuffix.EffectiveTLDPlusOne(host)
	if err != nil {
		return ""
	}
	docDomain, err := publicsuffix.EffectiveTLDPlusOne(strings.ToLower(doc.Hostname()))
	if err != nil || docDomain != domain {
		return ""
	}
	return doc.String()
}
