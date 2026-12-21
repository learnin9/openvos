package api

import (
	"archive/zip"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"openvos/internal/billing"
	"openvos/internal/telephony"
)

func TestCallCSVText(t *testing.T) {
	for _, test := range []struct{ input, want string }{
		{"00123", "00123"},
		{"上家甲,一号", "上家甲,一号"},
		{"=1+2", "'=1+2"},
		{" +123", "' +123"},
		{"\t123", "'\t123"},
		{"", ""},
	} {
		if got := csvText(test.input); got != test.want {
			t.Errorf("csvText(%q) = %q, 要求 %q", test.input, got, test.want)
		}
	}
}

func TestReportFailureReason(t *testing.T) {
	for _, test := range []struct {
		code         uint16
		reason, want string
	}{
		{480, "over_limit", "并发已满 480"},
		{480, "offline", "话机离线 480"},
		{480, "", "未接通 480"},
		{480, "other", "未接通 480"},
		{486, "over_limit", "未接通 486"},
	} {
		row := telephony.CallRecord{EndedBy: "failed", SIPCode: test.code, FailureReason: test.reason}
		if got := reportOutcome(row); got != test.want {
			t.Errorf("呼叫结果 %q，要求 %q", got, test.want)
		}
	}
}

func TestCustomerReportFields(t *testing.T) {
	record := telephony.CallRecord{Direction: "outbound", Account: "客户A", Carrier: "上游落地", CarrierAccountName: "专用上家",
		CarrierAccountNumber: "上家账单0001", SentCalled: "上家被叫", SentCaller: "上家主叫",
		Charges: &telephony.CallCharges{Sale: billing.Money(10000), Cost: billing.Money(9000), Profit: billing.Money(1000)}}
	for _, word := range []string{"成本", "毛利", "上家", "上游"} {
		if strings.Contains(strings.Join(reportHeaders("customer"), " ")+strings.Join(reportRow(record, "customer"), " "), word) {
			t.Fatalf("客户导出包含供应商字段 %s", word)
		}
	}
}

func TestCarrierReportNumbers(t *testing.T) {
	headers := reportHeaders("carrier")
	for _, charges := range []*telephony.CallCharges{nil, {}} {
		record := telephony.CallRecord{Caller: "1001", Called: "991001", SentCalled: "008613800000001", SentCaller: "02188880001", Charges: charges}
		row := reportRow(record, "carrier")
		if len(row) != len(headers) || headers[len(headers)-1] != "送出主叫" || row[len(row)-1] != record.SentCaller ||
			row[5] != record.Caller || row[6] != record.Called || row[7] != record.SentCalled {
			t.Fatalf("运营商导出号码与话单不符 %v", row)
		}
	}
}

func TestPDFReportVolumes(t *testing.T) {
	job := callExport{ID: 1, Period: "2026-01", Scope: "customer", Created: time.Now()}
	report, err := newPDFReport(t.TempDir(), job, reportHeaders(job.Scope))
	if errors.Is(err, errPDFFont) {
		t.Skip("测试机未安装中文 PDF 字体")
	}
	if err != nil {
		t.Fatal(err)
	}
	defer report.close()
	call := telephony.CallRecord{Direction: "outbound", Caller: "1001", Called: "02669", Account: "中文客户", CreatedAt: time.Now(), CallID: strings.Repeat("a", 90)}
	for i := 0; i < pdfVolumeRows+1; i++ {
		if err := report.write(reportRow(call, job.Scope)); err != nil {
			t.Fatal(err)
		}
	}
	path, err := report.finish()
	if err != nil || filepath.Ext(path) != ".zip" {
		t.Fatalf("PDF 分卷未生成，%s，%v", path, err)
	}
	archive, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	if len(archive.File) != 2 {
		t.Fatalf("实际生成 %d 卷", len(archive.File))
	}
	for _, vol := range archive.File {
		f, err := vol.Open()
		if err != nil {
			t.Fatal(err)
		}
		header := make([]byte, 5)
		_, err = io.ReadFull(f, header)
		_ = f.Close()
		if err != nil || string(header) != "%PDF-" {
			t.Fatalf("%s 不是 PDF，%v", vol.Name, err)
		}
	}
}
