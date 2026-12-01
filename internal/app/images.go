package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/shestakov2103/sitectl/internal/registry"
)

// ImageUpdate is an image of sites after a pull.
type ImageUpdate struct {
	Image   string
	Changed bool     // a new build was downloaded
	Sites   []string // sites that run on it
	Err     error
}

// PullImages downloads new builds of the images of the sites (every PHP version of the server and the static one).
// With apply, the sites on a changed image are recreated on it (one after another, each checked).
func (a *App) PullImages(ctx context.Context, apply bool) ([]ImageUpdate, error) {
	ctx = ctxOrBackground(ctx)
	cfg, err := a.Config()
	if err != nil {
		return nil, err
	}
	users := map[string][]string{}
	slugs, err := registry.ListSites(a.Layout)
	if err != nil {
		return nil, err
	}
	for _, slug := range slugs {
		s, err := registry.LoadSite(a.Layout, cfg, slug)
		if err != nil {
			continue
		}
		switch s.Type {
		case registry.TypePHP:
			users[cfg.PHPImage(s.PHP.Version)] = append(users[cfg.PHPImage(s.PHP.Version)], slug)
		case registry.TypeStatic:
			users[cfg.StaticImage()] = append(users[cfg.StaticImage()], slug)
		case registry.TypeApp:
			users[s.App.Image] = append(users[s.App.Image], slug)
		}
	}

	var images []string
	for _, v := range cfg.PHP.Versions {
		images = append(images, cfg.PHPImage(v))
	}
	images = append(images, cfg.StaticImage())
	for img := range users {
		if !slices.Contains(images, img) {
			images = append(images, img) // images of app sites
		}
	}

	var out []ImageUpdate
	var errs []error
	for _, img := range images {
		u := ImageUpdate{Image: img, Sites: users[img]}
		before := a.imageID(ctx, img)
		a.say("Загружаю %s…", img)
		if _, err := a.Docker.Run(ctx, "pull", "--quiet", img); err != nil {
			u.Err = fmt.Errorf("%s: %s", img, strings.TrimSpace(errorOutput(err)))
			errs = append(errs, u.Err)
			out = append(out, u)
			continue
		}
		u.Changed = a.imageID(ctx, img) != before
		out = append(out, u)
	}
	a.journal("images pull", "%d images", len(images))

	if apply {
		for _, u := range out {
			if !u.Changed {
				continue
			}
			for _, slug := range u.Sites {
				if err := a.Apply(ctx, slug); err != nil {
					errs = append(errs, fmt.Errorf("%s: %w", slug, err))
				}
			}
		}
	}
	return out, errors.Join(errs...)
}

func (a *App) imageID(ctx context.Context, image string) string {
	out, err := a.Docker.Run(ctx, "image", "inspect", "--format", "{{.Id}}", image)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}
