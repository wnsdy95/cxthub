package backendclient

import (
	"context"
	"net/http"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// ReportCollector sends, with PUT /repos/{repoID}/collector, what the
// collector of this computer says about itself: the pushes this clone made
// and what went wrong in its run. It replaces what the account stored for
// this machine; a push that was reported stays reported.
//
// A server from before cloud collectors refuses a report that names the
// cloud session, because it refuses every field it does not know. Only that
// refusal is answered, by sending the report once more without the session
// and without saying the computer is short-lived: such a server stores the
// collector under the machine's name, as before.
func (c *BackendClient) ReportCollector(ctx context.Context, repoID string, report domain.CollectorReport) error {
	if err := domain.ValidateContentHash(domain.ContentHash(repoID)); err != nil {
		return err
	}
	if report.Pushes == nil {
		report.Pushes = []domain.RecordedPush{}
	}
	path := c.reposPath(repoID) + "/collector"
	err := c.doLimited(ctx, http.MethodPut, path, report, nil, 1<<20)
	if err != nil && (report.Cloud != nil || report.ShortLived) && (refusesField(err, "cloud_session") || refusesField(err, "short_lived")) {
		err = c.doLimited(ctx, http.MethodPut, path, report.WithoutCloud(), nil, 1<<20)
	}
	return err
}
