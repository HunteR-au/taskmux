package config

import (
	"fmt"
	"net/url"
	"strings"
)

// GitLabHost is a GitLab of your own, for finish --pr. gitlab.com needs none.
type GitLabHost struct {
	Host string `json:"host"`          // as in the address of the remote, without a port
	URL  string `json:"url,omitempty"` // of its pages, when the remote does not tell: https://<host> for ssh
}

const gitLabCom = "gitlab.com"

// GitLabFor finds the settings for the host of a remote. gitlab.com is always
// known.
func (c *Config) GitLabFor(host string) (GitLabHost, bool) {
	for _, g := range c.GitLab {
		if strings.EqualFold(g.Host, host) {
			return g, true
		}
	}
	if strings.EqualFold(host, gitLabCom) {
		return GitLabHost{Host: gitLabCom}, true
	}
	return GitLabHost{}, false
}

func (g GitLabHost) check() error {
	if g.Host == "" {
		return fmt.Errorf("host is missing")
	}
	if strings.ContainsAny(g.Host, "/:@ ") {
		return fmt.Errorf("host must be a name such as git.example.com, not %q", g.Host)
	}
	if g.URL == "" {
		return nil
	}
	u, err := url.Parse(g.URL)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("url must be an address such as https://git.example.com, not %q", g.URL)
	}
	return nil
}

func (c *Config) checkGitLab() error {
	seen := map[string]bool{}
	for i, g := range c.GitLab {
		if err := g.check(); err != nil {
			return fmt.Errorf("gitlab: host %d: %w", i+1, err)
		}
		if seen[strings.ToLower(g.Host)] {
			return fmt.Errorf("gitlab: %s is there twice", g.Host)
		}
		seen[strings.ToLower(g.Host)] = true
	}
	return nil
}
