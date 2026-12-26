package main

import (
	"context"
	"fmt"
	"strings"
)

// # The distro commit a site pins
//
// A site names the one distro commit it renders with, in a file at its root:
// the commit's full hash on a line of its own, and nothing else. So the
// signed site commit decides both halves of the pair, and a push to the
// distro's main changes no cluster that renders with the site until the site
// moves its pin.
//
// site-pin refuses a candidate of any other distro commit, and a site commit
// with no pin. The pin itself is no authority: signed-commit and on-main
// check the distro commit it names, as they check any other.

// sitePinFile holds the pin, from the site's root. The render worker reads
// it too (images/render-worker, pinnedPair), with the same form.
const sitePinFile = "distro.commit"

// parsePin is the commit data, the content of a sitePinFile, pins. Its error
// does not quote the file, which is private.
func parsePin(data string) (string, error) {
	rev, ok := strings.CutSuffix(data, "\n")
	if !ok || !hexRevision.MatchString(rev) {
		return "", fmt.Errorf("%s is not one full commit hash on a line of its own", sitePinFile)
	}
	return rev, nil
}

// checkSitePin passes when the site commit pins rev, a distro commit.
func (p *promoter) checkSitePin(ctx context.Context, siteRev, rev string) error {
	files, err := p.site.co.tree(ctx, siteRev, sitePinFile)
	if err != nil {
		return fmt.Errorf("the site's %s at %s: %w", sitePinFile, short(siteRev), err)
	}
	data, ok := files[sitePinFile]
	if !ok {
		return fmt.Errorf("the site commit %s holds no %s, which names the distro commit it renders with", siteRev, sitePinFile)
	}
	pin, err := parsePin(string(data))
	if err != nil {
		return fmt.Errorf("the site commit %s: %w", siteRev, err)
	}
	if pin != rev {
		return fmt.Errorf("the site commit %s pins the distro commit %s, not %s", siteRev, pin, rev)
	}
	return nil
}
