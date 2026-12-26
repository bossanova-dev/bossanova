package server

import (
	"errors"

	"github.com/recurser/bossalib/linearurl"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain/repotrust"
)

var (
	errLinearRepoUntrusted = errors.New("linear API key withheld: .boss-skills.json sets trackerConfig.linear.apiUrl and the repository is not trusted")
	errLinearURLUnusable   = errors.New("linear API key withheld: trackerConfig.linear.apiUrl in .boss-skills.json is not an https URL without userinfo")
)

func linearEndpoint(repo *models.Repo) (string, error) {
	trusted := repotrust.Allowed(repo)
	endpoint, withhold := linearurl.Read(repo.LocalPath).Endpoint(trusted)
	switch {
	case !withhold:
		return endpoint, nil
	case !trusted:
		return "", errLinearRepoUntrusted
	default:
		return "", errLinearURLUnusable
	}
}
