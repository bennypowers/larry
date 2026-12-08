package providers

import (
	"testing"

	"bennypowers.dev/larry/internal/remoteid"
)

// ---- TestResolveProviderFromURL_GitHub ----

func TestResolveProviderFromURL_GitHub(t *testing.T) {
	tests := []string{
		"https://github.com/golang/go",
		"http://github.com/owner/repo",
		"git@github.com:owner/repo.git",
		"https://github.com/torvalds/linux",
	}
	for _, url := range tests {
		t.Run(url, func(t *testing.T) {
			rtype := ResolveProviderFromURL(url)
			if rtype != remoteid.TypeGitHub {
				t.Errorf("ResolveProviderFromURL(%q) = %v, want %v", url, rtype, remoteid.TypeGitHub)
			}
		})
	}
}

// ---- TestResolveProviderFromURL_PyPI ----

func TestResolveProviderFromURL_PyPI(t *testing.T) {
	tests := []string{
		"https://pypi.org/project/requests",
		"https://pypi.org/project/numpy/#files",
		"https://files.pythonhosted.org/packages/requests-2.28.0.tar.gz",
	}
	for _, url := range tests {
		t.Run(url, func(t *testing.T) {
			rtype := ResolveProviderFromURL(url)
			if rtype != remoteid.TypePyPI {
				t.Errorf("ResolveProviderFromURL(%q) = %v, want %v", url, rtype, remoteid.TypePyPI)
			}
		})
	}
}

// ---- TestResolveProviderFromURL_NPM ----

func TestResolveProviderFromURL_NPM(t *testing.T) {
	tests := []string{
		"https://registry.npmjs.org/lodash",
		"https://npmjs.com/package/lodash",
		"https://www.npmjs.com/package/react",
	}
	for _, url := range tests {
		t.Run(url, func(t *testing.T) {
			rtype := ResolveProviderFromURL(url)
			if rtype != remoteid.TypeNPM {
				t.Errorf("ResolveProviderFromURL(%q) = %v, want %v", url, rtype, remoteid.TypeNPM)
			}
		})
	}
}

// ---- TestResolveProviderFromURL_GitLab ----

func TestResolveProviderFromURL_GitLab(t *testing.T) {
	tests := []string{
		"https://gitlab.com/groups/project",
		"https://gitlab.com/mygroup/myproject",
		"https://gitlab.com/freeipa/freeipa",
	}
	for _, url := range tests {
		t.Run(url, func(t *testing.T) {
			rtype := ResolveProviderFromURL(url)
			if rtype != remoteid.TypeGitLab {
				t.Errorf("ResolveProviderFromURL(%q) = %v, want %v", url, rtype, remoteid.TypeGitLab)
			}
		})
	}
}

// ---- TestResolveProviderFromURL_Codeberg ----

func TestResolveProviderFromURL_Codeberg(t *testing.T) {
	tests := []string{
		"https://codeberg.org/owner/repo",
		"http://codeberg.org/user/project",
	}
	for _, url := range tests {
		t.Run(url, func(t *testing.T) {
			rtype := ResolveProviderFromURL(url)
			if rtype != remoteid.TypeCodeberg {
				t.Errorf("ResolveProviderFromURL(%q) = %v, want %v", url, rtype, remoteid.TypeCodeberg)
			}
		})
	}
}

// ---- TestResolveProviderFromURL_SourceHut ----

func TestResolveProviderFromURL_SourceHut(t *testing.T) {
	tests := []string{
		"https://git.sr.ht/~user/project",
		"git://git.sr.ht/~user/project",
	}
	for _, url := range tests {
		t.Run(url, func(t *testing.T) {
			rtype := ResolveProviderFromURL(url)
			if rtype != remoteid.TypeSourceHut {
				t.Errorf("ResolveProviderFromURL(%q) = %v, want %v", url, rtype, remoteid.TypeSourceHut)
			}
		})
	}
}

// ---- TestResolveProviderFromURL_Unknown ----

func TestResolveProviderFromURL_Unknown(t *testing.T) {
	tests := []string{
		"https://example.com/something",
		"https://bitbucket.org/owner/repo",
		"https://raw.githubusercontent.com/owner/repo/main/README.md",
		"",
		"  ",
		"not-a-url",
	}
	for _, url := range tests {
		t.Run(url, func(t *testing.T) {
			rtype := ResolveProviderFromURL(url)
			if rtype != remoteid.TypeUnknown {
				t.Errorf("ResolveProviderFromURL(%q) = %v, want %v", url, rtype, remoteid.TypeUnknown)
			}
		})
	}
}

// ---- TestResolveProviderFromURL_DistinctProviders ----

func TestResolveProviderFromURL_DistinctProviders(t *testing.T) {
	tests := []struct {
		url  string
		want remoteid.RemoteIdType
	}{
		{"https://github.com/golang/go", remoteid.TypeGitHub},
		{"https://pypi.org/project/requests", remoteid.TypePyPI},
		{"https://registry.npmjs.org/lodash", remoteid.TypeNPM},
		{"https://gitlab.com/groups/project", remoteid.TypeGitLab},
		{"https://codeberg.org/owner/repo", remoteid.TypeCodeberg},
		{"https://git.sr.ht/~user/project", remoteid.TypeSourceHut},
	}
	for _, tt := range tests {
		t.Run(tt.url, func(t *testing.T) {
			got := ResolveProviderFromURL(tt.url)
			if got != tt.want {
				t.Errorf("ResolveProviderFromURL(%q) = %v, want %v", tt.url, got, tt.want)
			}
		})
	}
}

// ---- TestResolveRemoteIdFromURL_GitHub ----

// ---- TestResolveRemoteIdFromURL_PyPI ----

// ---- TestResolveRemoteIdFromURL_NPM ----

// ---- TestResolveRemoteIdFromURL_Unknown ----

// ---- TestResolveProviderFromURL_NPM_Scoped ----

func TestResolveProviderFromURL_NPM_Scoped(t *testing.T) {
	tests := []string{
		"https://registry.npmjs.org/@angular/core",
		"https://npmjs.com/package/@angular/core",
		"https://www.npmjs.com/package/@types/node",
	}
	for _, url := range tests {
		t.Run(url, func(t *testing.T) {
			rtype := ResolveProviderFromURL(url)
			if rtype != remoteid.TypeNPM {
				t.Errorf("ResolveProviderFromURL(%q) = %v, want %v", url, rtype, remoteid.TypeNPM)
			}
		})
	}
}

// ---- TestResolveProviderFromURL_PyPI_Simple ----

func TestResolveProviderFromURL_PyPI_Simple(t *testing.T) {
	tests := []string{
		"https://pypi.org/simple/requests/",
		"https://pypi.org/simple/requests",
		"https://pypi.org/simple/numpy/",
	}
	for _, url := range tests {
		t.Run(url, func(t *testing.T) {
			rtype := ResolveProviderFromURL(url)
			if rtype != remoteid.TypePyPI {
				t.Errorf("ResolveProviderFromURL(%q) = %v, want %v", url, rtype, remoteid.TypePyPI)
			}
		})
	}
}

// ---- TestResolveProviderFromURL_GitHub_Clone ----

func TestResolveProviderFromURL_GitHub_Clone(t *testing.T) {
	tests := []string{
		"git+ssh://git@github.com/owner/repo.git",
		"git@github.com:owner/repo.git",
		"https://github.com/owner/repo.git",
	}
	for _, url := range tests {
		t.Run(url, func(t *testing.T) {
			rtype := ResolveProviderFromURL(url)
			if rtype != remoteid.TypeGitHub {
				t.Errorf("ResolveProviderFromURL(%q) = %v, want %v", url, rtype, remoteid.TypeGitHub)
			}
		})
	}
}

// ---- TestResolveRemoteIdFromURL_GitLab_Group ----

// ---- TestResolveRemoteIdFromURL_NPM_Scoped ----

// ---- TestResolveRemoteIdFromURL_PyPI_Simple ----

// ---- TestProviderTypes ----
