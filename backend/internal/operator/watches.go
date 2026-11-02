package operator

import (
	"context"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func (r *Reconciler) requestsForObject(ctx context.Context, object client.Object) []ctrl.Request {
	return r.canonicalRequestsForObject(ctx, object)
}
