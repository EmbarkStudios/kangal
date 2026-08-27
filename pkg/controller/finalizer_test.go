package controller

import (
	"context"
	goerrors "errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	coreV1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metaV1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
	"k8s.io/client-go/util/workqueue"

	loadTestV1 "github.com/hellofresh/kangal/pkg/kubernetes/apis/loadtest/v1"
	kangalfake "github.com/hellofresh/kangal/pkg/kubernetes/generated/clientset/versioned/fake"
)

func deletedLoadTest(finalizers ...string) *loadTestV1.LoadTest {
	now := metaV1.Now()
	return &loadTestV1.LoadTest{
		ObjectMeta: metaV1.ObjectMeta{
			Name:              "loadtest-name",
			DeletionTimestamp: &now,
			Finalizers:        finalizers,
		},
		Status: loadTestV1.LoadTestStatus{Namespace: "loadtest-name"},
	}
}

func TestFinalizeLoadTest(t *testing.T) {
	t.Run("holds the finalizer while the namespace still exists", func(t *testing.T) {
		loadTest := deletedLoadTest(loadTestFinalizer)
		kubeClient := k8sfake.NewSimpleClientset(&coreV1.Namespace{
			ObjectMeta: metaV1.ObjectMeta{Name: "loadtest-name"},
		})
		kangalClient := kangalfake.NewSimpleClientset(loadTest)
		c := &Controller{
			kubeClientSet:   kubeClient,
			kangalClientSet: kangalClient,
			workQueue:       workqueue.NewNamedRateLimitingQueue(workqueue.DefaultControllerRateLimiter(), "test"),
			logger:          zap.NewNop(),
		}

		require.NoError(t, c.finalizeLoadTest(context.Background(), "loadtest-name", loadTest, zap.NewNop()))

		_, err := kubeClient.CoreV1().Namespaces().Get(context.Background(), "loadtest-name", metaV1.GetOptions{})
		assert.True(t, k8serrors.IsNotFound(err), "namespace should have been deleted")

		stored, err := kangalClient.KangalV1().LoadTests().Get(context.Background(), "loadtest-name", metaV1.GetOptions{})
		require.NoError(t, err)
		assert.Contains(t, stored.Finalizers, loadTestFinalizer, "finalizer must be held until the namespace is gone")
	})

	t.Run("releases the finalizer once the namespace is gone", func(t *testing.T) {
		loadTest := deletedLoadTest(loadTestFinalizer)
		kangalClient := kangalfake.NewSimpleClientset(loadTest)
		c := &Controller{
			kubeClientSet:   k8sfake.NewSimpleClientset(),
			kangalClientSet: kangalClient,
			workQueue:       workqueue.NewNamedRateLimitingQueue(workqueue.DefaultControllerRateLimiter(), "test"),
			logger:          zap.NewNop(),
		}

		require.NoError(t, c.finalizeLoadTest(context.Background(), "loadtest-name", loadTest, zap.NewNop()))

		stored, err := kangalClient.KangalV1().LoadTests().Get(context.Background(), "loadtest-name", metaV1.GetOptions{})
		require.NoError(t, err)
		assert.NotContains(t, stored.Finalizers, loadTestFinalizer)
	})

	t.Run("releases the finalizer when namespace deletion is forbidden", func(t *testing.T) {
		loadTest := deletedLoadTest(loadTestFinalizer)
		kubeClient := k8sfake.NewSimpleClientset(&coreV1.Namespace{
			ObjectMeta: metaV1.ObjectMeta{Name: "loadtest-name"},
		})
		kubeClient.PrependReactor("delete", "namespaces",
			func(k8stesting.Action) (bool, runtime.Object, error) {
				return true, nil, k8serrors.NewForbidden(
					schema.GroupResource{Resource: "namespaces"}, "loadtest-name", goerrors.New("no permission"))
			})
		kangalClient := kangalfake.NewSimpleClientset(loadTest)
		c := &Controller{
			kubeClientSet:   kubeClient,
			kangalClientSet: kangalClient,
			workQueue:       workqueue.NewNamedRateLimitingQueue(workqueue.DefaultControllerRateLimiter(), "test"),
			logger:          zap.NewNop(),
		}

		require.NoError(t, c.finalizeLoadTest(context.Background(), "loadtest-name", loadTest, zap.NewNop()))

		stored, err := kangalClient.KangalV1().LoadTests().Get(context.Background(), "loadtest-name", metaV1.GetOptions{})
		require.NoError(t, err)
		assert.NotContains(t, stored.Finalizers, loadTestFinalizer,
			"a loadtest must not stay stuck terminating when the namespace cannot be deleted")
	})

	t.Run("does nothing for a loadtest without the finalizer", func(t *testing.T) {
		loadTest := deletedLoadTest()
		kubeClient := k8sfake.NewSimpleClientset(&coreV1.Namespace{
			ObjectMeta: metaV1.ObjectMeta{Name: "loadtest-name"},
		})
		c := &Controller{
			kubeClientSet:   kubeClient,
			kangalClientSet: kangalfake.NewSimpleClientset(loadTest),
			workQueue:       workqueue.NewNamedRateLimitingQueue(workqueue.DefaultControllerRateLimiter(), "test"),
			logger:          zap.NewNop(),
		}

		require.NoError(t, c.finalizeLoadTest(context.Background(), "loadtest-name", loadTest, zap.NewNop()))

		_, err := kubeClient.CoreV1().Namespaces().Get(context.Background(), "loadtest-name", metaV1.GetOptions{})
		assert.NoError(t, err, "namespace should be left to the garbage collector")
	})
}
