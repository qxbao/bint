package app

import "testing"

func TestDoctorFixDynamicRecordIsValid(t *testing.T) {
	if err := (DoctorFixOptions{Kind: FixDynamicRecord}).Validate(); err != nil {
		t.Fatalf("FixDynamicRecord phải chạy qua FixDoctor: %v", err)
	}
	steps, err := DescribeDoctorFix(t.Context(), t.TempDir(), DoctorFixOptions{Kind: FixDynamicRecord})
	if err != nil || len(steps) != 1 {
		t.Fatalf("DescribeDoctorFix = %v, %v", steps, err)
	}
}
