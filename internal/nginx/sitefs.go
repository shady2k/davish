package nginx

import (
	"context"
	"path"
	"sort"
	"strings"

	"davish/internal/conn"
)

// siteFS is where List reads sites from: the server over SFTP, or a copy
// out of a container.
type siteFS interface {
	// names lists the files and links directly in dir.
	names(dir string) []string
	// linkTarget returns an empty target for an existing regular entry.
	linkTarget(p string) (string, error)
	// read returns a file's text, following links.
	read(p string) (string, error)
}

// hostFS reads the selected host.
type hostFS struct {
	ctx context.Context
	sc  conn.FileOps
}

func (f hostFS) names(dir string) []string { return dirNames(f.ctx, f.sc, dir) }

func (f hostFS) linkTarget(p string) (string, error) {
	info, err := f.sc.Stat(f.ctx, p)
	return info.LinkTarget, err
}

func (f hostFS) read(p string) (string, error) { return readFile(f.ctx, f.sc, p) }

// listSites returns the sites of sites-available, sites-enabled and
// conf.d, sorted by name, read but without their certificates.
func listSites(fsys siteFS) []Site {
	sites := map[string]*Site{}
	for _, name := range fsys.names(DirAvailable) {
		sites[name] = &Site{Name: name, Path: path.Join(DirAvailable, name), Kind: KindSite, Toggleable: true}
	}
	for _, name := range fsys.names(DirEnabled) {
		p := path.Join(DirEnabled, name)
		target, err := fsys.linkTarget(p)
		if err != nil {
			continue
		}
		site := sites[name]
		if target != "" && site != nil && resolve(DirEnabled, target) == site.Path {
			site.Enabled = true
			continue
		}
		// A standalone entry or a link to somewhere else is its own site.
		sites["enabled:"+name] = &Site{Name: name, Path: p, Kind: KindSite, Enabled: true}
	}
	for _, name := range fsys.names(DirConfD) {
		if strings.HasSuffix(name, ".conf") {
			sites["conf:"+name] = &Site{Name: name, Path: path.Join(DirConfD, name), Kind: KindConf, Enabled: true}
		}
	}

	out := make([]Site, 0, len(sites))
	for _, site := range sites {
		readSite(fsys, site)
		out = append(out, *site)
	}
	sortSites(out)
	return out
}

// readSite parses the site's file into its server blocks and upstreams.
func readSite(fsys siteFS, site *Site) {
	site.Servers, site.Upstreams, site.Certs = []Server{}, []string{}, []Cert{}
	text, err := fsys.read(site.Path)
	if err != nil {
		site.Error = "unreadable"
		return
	}
	p := Parse(text)
	site.Servers, site.Upstreams = p.Servers, p.Upstreams
}

func sortSites(out []Site) {
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].Path < out[j].Path
	})
}
