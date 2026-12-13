package main

import "testing"

func TestResolveRepoSpec(t *testing.T) {
	tests := []struct {
		name        string
		spec        string
		defaultUser string
		wantHost    string
		wantOwner   string
		wantRepo    string
		wantURL     string
		wantErr     bool
	}{
		{
			name:        "short name with default user",
			spec:        "dotfiles",
			defaultUser: "kachick",
			wantHost:    "github.com",
			wantOwner:   "kachick",
			wantRepo:    "dotfiles",
			wantURL:     "https://github.com/kachick/dotfiles.git",
		},
		{
			name:        "short name without default user",
			spec:        "dotfiles",
			defaultUser: "",
			wantErr:     true,
		},
		{
			name:      "owner and repo",
			spec:      "kachick/dotfiles",
			wantHost:  "github.com",
			wantOwner: "kachick",
			wantRepo:  "dotfiles",
			wantURL:   "https://github.com/kachick/dotfiles.git",
		},
		{
			name:      "host owner and repo",
			spec:      "gitlab.com/owner/repo",
			wantHost:  "gitlab.com",
			wantOwner: "owner",
			wantRepo:  "repo",
			wantURL:   "https://gitlab.com/owner/repo.git",
		},
		{
			name:      "https URL without suffix",
			spec:      "https://github.com/kachick/dotfiles",
			wantHost:  "github.com",
			wantOwner: "kachick",
			wantRepo:  "dotfiles",
			wantURL:   "https://github.com/kachick/dotfiles.git",
		},
		{
			name:      "https URL with .git suffix",
			spec:      "https://github.com/kachick/dotfiles.git",
			wantHost:  "github.com",
			wantOwner: "kachick",
			wantRepo:  "dotfiles",
			wantURL:   "https://github.com/kachick/dotfiles.git",
		},
		{
			name:      "ssh URL preserved",
			spec:      "ssh://git@github.com/kachick/dotfiles.git",
			wantHost:  "github.com",
			wantOwner: "kachick",
			wantRepo:  "dotfiles",
			wantURL:   "ssh://git@github.com/kachick/dotfiles.git",
		},
		{
			name:      "git URL preserved",
			spec:      "git://github.com/kachick/dotfiles.git",
			wantHost:  "github.com",
			wantOwner: "kachick",
			wantRepo:  "dotfiles",
			wantURL:   "git://github.com/kachick/dotfiles.git",
		},
		{
			name:      "scp syntax with .git",
			spec:      "git@github.com:kachick/dotfiles.git",
			wantHost:  "github.com",
			wantOwner: "kachick",
			wantRepo:  "dotfiles",
			wantURL:   "git@github.com:kachick/dotfiles.git",
		},
		{
			name:      "scp syntax without .git",
			spec:      "git@github.com:kachick/dotfiles",
			wantHost:  "github.com",
			wantOwner: "kachick",
			wantRepo:  "dotfiles",
			wantURL:   "git@github.com:kachick/dotfiles.git",
		},
		{
			name:    "empty spec",
			spec:    "",
			wantErr: true,
		},
		{
			name:    "parent traversal two segments",
			spec:    "../evil",
			wantErr: true,
		},
		{
			name:    "parent traversal three segments",
			spec:    "../owner/repo",
			wantErr: true,
		},
		{
			name:    "too many segments",
			spec:    "a/b/c/d",
			wantErr: true,
		},
		{
			name:    "unsupported scheme",
			spec:    "ftp://github.com/kachick/dotfiles",
			wantErr: true,
		},
		{
			name:    "colon without user",
			spec:    "github.com:kachick/dotfiles",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			host, owner, repo, cloneURL, err := resolveRepoSpec(tt.spec, tt.defaultUser)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("resolveRepoSpec(%q) succeeded (%s/%s/%s, %s), want error", tt.spec, host, owner, repo, cloneURL)
				}
				return
			}
			if err != nil {
				t.Fatalf("resolveRepoSpec(%q) unexpected error: %v", tt.spec, err)
			}
			if host != tt.wantHost || owner != tt.wantOwner || repo != tt.wantRepo || cloneURL != tt.wantURL {
				t.Errorf("got (%q, %q, %q, %q), want (%q, %q, %q, %q)",
					host, owner, repo, cloneURL, tt.wantHost, tt.wantOwner, tt.wantRepo, tt.wantURL)
			}
		})
	}
}
