package api

import (
	"context"

	"ThroneCore/crown/update"
)

// updateSource is where CrownCheckUpdate reads releases from without a test source; tests replace it.
var updateSource = update.GitHub

// CheckUpdate answers CrownCheckUpdate. The lists download the way the apps' traffic goes, as the check configuration
// does: a whitelist can close GitHub.
func CheckUpdate(ctx context.Context, request *CheckUpdateRequest) (*CheckUpdateResponse, error) {
	checker := &update.Checker{
		Source: updateSource,
		Dialer: func() update.DialFunc {
			if dial := currentDialer(); dial != nil {
				return update.DialFunc(dial)
			}
			return nil
		},
	}
	if request.GetSource() != "" {
		source, err := update.TestSource(request.GetSource())
		if err != nil {
			return nil, err
		}
		// A test source is on this machine: through the proxy outbound it would be the server's loopback.
		checker.Source, checker.Dialer = source, nil
	}
	offer, err := checker.Check(ctx, update.Request{
		Current:      request.GetCurrentVersion(),
		AllowPreview: request.GetAllowPreview(),
		Platform:     request.GetPlatform(),
	})
	if err != nil || offer == nil {
		return &CheckUpdateResponse{}, err
	}
	return &CheckUpdateResponse{
		Found:   true,
		Version: offer.Version.String(),
		Preview: offer.Preview,
		Notes:   offer.Notes,
		PageUrl: offer.PageURL,
		File:    offer.File,
		FileUrl: offer.FileURL,
		Sha256:  offer.SHA256,
		Size:    offer.Size,
	}, nil
}
