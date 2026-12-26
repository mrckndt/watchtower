package metrics_test

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/mrckndt/watchtower/pkg/api"
	metricsAPI "github.com/mrckndt/watchtower/pkg/api/metrics"
	"github.com/mrckndt/watchtower/pkg/metrics"
)

const (
	token  = "123123123"
	getURL = "http://localhost:8080/v1/metrics"
)

func TestMetrics(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Metrics Suite")
}

func getWithToken(handler http.Handler) map[string]string {
	metricMap := map[string]string{}
	respWriter := httptest.NewRecorder()

	req := httptest.NewRequest("GET", getURL, nil)
	req.Header.Add("Authorization", fmt.Sprintf("Bearer %s", token))

	handler.ServeHTTP(respWriter, req)

	res := respWriter.Result()
	body, _ := io.ReadAll(res.Body)

	for line := range strings.SplitSeq(string(body), "\n") {
		if len(line) < 1 || line[0] == '#' {
			continue
		}
		parts := strings.Split(line, " ")
		metricMap[parts[0]] = parts[1]
	}

	return metricMap
}

var _ = Describe("the metrics API", func() {
	httpAPI := api.New(token)
	m, err := metricsAPI.New()
	Expect(err).NotTo(HaveOccurred())

	handleReq := httpAPI.RequireToken(m.Handle)
	tryGetMetrics := func() map[string]string { return getWithToken(handleReq) }

	It("should serve metrics", func() {
		baseline := tryGetMetrics()
		Expect(baseline).To(HaveKey("watchtower_scans_total"))
		baselineTotal, err := strconv.Atoi(baseline["watchtower_scans_total"])
		Expect(err).NotTo(HaveOccurred())
		baselineSkipped, err := strconv.Atoi(baseline["watchtower_scans_skipped"])
		Expect(err).NotTo(HaveOccurred())

		metric := &metrics.Metric{
			Scanned: 4,
			Updated: 3,
			Failed:  1,
		}

		Expect(metrics.RegisterScan(metric)).To(Succeed())
		Eventually(m.Metrics.QueueIsEmpty).Should(BeTrue())

		Eventually(tryGetMetrics).Should(SatisfyAll(
			HaveKeyWithValue("watchtower_containers_updated", "3"),
			HaveKeyWithValue("watchtower_containers_failed", "1"),
			HaveKeyWithValue("watchtower_containers_scanned", "4"),
			HaveKeyWithValue("watchtower_scans_total", strconv.Itoa(baselineTotal+1)),
			HaveKeyWithValue("watchtower_scans_skipped", strconv.Itoa(baselineSkipped)),
		))

		for range 3 {
			Expect(metrics.RegisterScan(nil)).To(Succeed())
		}
		Eventually(m.Metrics.QueueIsEmpty).Should(BeTrue())

		Eventually(tryGetMetrics).Should(SatisfyAll(
			HaveKeyWithValue("watchtower_scans_total", strconv.Itoa(baselineTotal+4)),
			HaveKeyWithValue("watchtower_scans_skipped", strconv.Itoa(baselineSkipped+3)),
		))
	})
})
