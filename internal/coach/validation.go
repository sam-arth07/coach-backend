package coach

import (
	"fmt"
	"math"

	"coach-backend/internal/platform/apierror"
)

func validationErrorf(format string, args ...any) error {
	return apierror.Validation(fmt.Sprintf(format, args...))
}

// validateProfileWrite checks the fields a coach can set through
// PUT /me/coach-profile: negative price/experience are rejected, and the
// enum-backed values (deliveryMode, audienceTypes, batchTypes, sessionDays) are checked
// against the guide §3 value sets rather than stored as-is. It deliberately
// does not touch verificationStatus (guide §9: no self-serve verify).
func validateProfileWrite(p coachProfileUpdate) error {
	if p.PricePerSession != nil && *p.PricePerSession < 0 {
		return validationErrorf("pricePerSession must not be negative")
	}
	if p.ExperienceYears != nil && *p.ExperienceYears < 0 {
		return validationErrorf("experienceYears must not be negative")
	}
	if mode := trimToNil(derefString(p.DeliveryMode.Value)); mode != nil {
		if _, ok := validDeliveryModes[*mode]; !ok {
			return validationErrorf("deliveryMode has invalid value %q", *mode)
		}
	}
	if err := validateEnumSlice(p.AudienceTypes, validAudienceTypes, "audienceTypes"); err != nil {
		return err
	}
	if err := validateEnumSlice(p.BatchTypes, validBatchTypes, "batchTypes"); err != nil {
		return err
	}
	if err := validateEnumSlice(p.SessionDays, validDaysOfWeek, "sessionDays"); err != nil {
		return err
	}
	for _, pkg := range p.Packages {
		if pkg.HourlyPrice < 0 {
			return validationErrorf("packages[].hourlyPrice must not be negative")
		}
		if pkg.MonthlyPrice < 0 {
			return validationErrorf("packages[].monthlyPrice must not be negative")
		}
		if pkg.HourlyPrice > math.MaxInt32 || pkg.MonthlyPrice > math.MaxInt32 {
			return validationErrorf("packages[] price is too large")
		}
	}
	// These are Postgres integer columns.
	if p.PricePerSession != nil && *p.PricePerSession > math.MaxInt32 {
		return validationErrorf("pricePerSession is too large")
	}
	if p.ExperienceYears != nil && *p.ExperienceYears > math.MaxInt32 {
		return validationErrorf("experienceYears is too large")
	}
	return nil
}
