-- Dates on which a coach can't be booked, whatever their weekly hours say. A
-- date is a calendar day in the time zone of their booking_settings.
CREATE TABLE booking_days_off (
    coach_user_id   UUID NOT NULL REFERENCES booking_settings(coach_user_id) ON DELETE CASCADE,
    day             DATE NOT NULL,
    PRIMARY KEY (coach_user_id, day)
);
