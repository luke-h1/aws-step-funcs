package imports

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/luke-h1/aws-step-funcs/internal/claimcheck"
)

const maxRejectedInOutput = 20

type SummaryInput struct {
	ImportID            string              `json:"importId"`
	ResultWriterDetails ResultWriterDetails `json:"resultWriterDetails"`
}

type ResultWriterDetails struct {
	Bucket string `json:"Bucket"`
	Key    string `json:"Key"`
}

type Summary struct {
	ImportID         string         `json:"importId"`
	BatchesSucceeded int            `json:"batchesSucceeded"`
	BatchesFailed    int            `json:"batchesFailed"`
	OrdersStarted    int            `json:"ordersStarted"`
	Duplicates       int            `json:"duplicates"`
	RowsRejected     int            `json:"rowsRejected"`
	RejectedSample   []RowReject    `json:"rejectedSample"`
	Report           claimcheck.Ref `json:"report"`
}

type manifest struct {
	ResultFiles struct {
		Failed    []resultFile `json:"FAILED"`
		Succeeded []resultFile `json:"SUCCEEDED"`
	} `json:"ResultFiles"`
}

type resultFile struct {
	Key string `json:"Key"`
}

// childResult is one child execution in a ResultWriter file. Output is the
// child's JSON output encoded a second time as a string.
type childResult struct {
	Status string `json:"Status"`
	Output string `json:"Output"`
	Error  string `json:"Error"`
	Cause  string `json:"Cause"`
}

type report struct {
	Summary  Summary     `json:"summary"`
	Rejected []RowReject `json:"rejected"`
	Failures []string    `json:"failures"`
}

type Results struct {
	Store *claimcheck.Store
}

func (r *Results) Handle(ctx context.Context, in SummaryInput) (Summary, error) {
	var m manifest
	if err := r.getJSON(ctx, in.ResultWriterDetails.Bucket, in.ResultWriterDetails.Key, &m); err != nil {
		return Summary{}, fmt.Errorf("manifest: %w", err)
	}

	rep := report{Summary: Summary{ImportID: in.ImportID}, Rejected: []RowReject{}, Failures: []string{}}
	for _, f := range slices.Concat(m.ResultFiles.Succeeded, m.ResultFiles.Failed) {
		if err := r.addFile(ctx, in.ResultWriterDetails.Bucket, f.Key, &rep); err != nil {
			return Summary{}, err
		}
	}

	ref, err := r.Store.PutJSON(ctx, "imports/"+in.ImportID+"/report.json", rep)
	if err != nil {
		return Summary{}, err
	}
	s := rep.Summary
	s.RowsRejected = len(rep.Rejected)
	s.RejectedSample = rep.Rejected[:min(len(rep.Rejected), maxRejectedInOutput)]
	s.Report = ref
	return s, nil
}

func (r *Results) addFile(ctx context.Context, bucket, key string, rep *report) error {
	var children []childResult
	if err := r.getJSON(ctx, bucket, key, &children); err != nil {
		return fmt.Errorf("result file %s: %w", key, err)
	}
	for _, c := range children {
		if c.Status != "SUCCEEDED" {
			rep.Summary.BatchesFailed++
			rep.Failures = append(rep.Failures, c.Error+": "+c.Cause)
			continue
		}
		out, err := DecodeChildOutput(c.Output)
		if err != nil {
			return err
		}
		rep.Summary.BatchesSucceeded++
		rep.Summary.OrdersStarted += out.Started
		rep.Summary.Duplicates += out.Duplicates
		rep.Rejected = append(rep.Rejected, out.Rejected...)
	}
	return nil
}

func (r *Results) getJSON(ctx context.Context, bucket, key string, v any) error {
	body, err := r.Store.Get(ctx, claimcheck.Ref{Bucket: bucket, Key: key})
	if err != nil {
		return err
	}
	return json.Unmarshal(body, v)
}

func DecodeChildOutput(raw string) (BatchOutput, error) {
	var out BatchOutput
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return BatchOutput{}, fmt.Errorf("decode child output: %w", err)
	}
	return out, nil
}
