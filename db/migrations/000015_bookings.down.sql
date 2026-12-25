DROP VIEW thread_replies;
ALTER TABLE messages DROP COLUMN automatic;
DROP VIEW booking_details;
DROP TABLE bookings;
DROP TABLE booking_hours;
DROP TABLE booking_settings;
DROP EXTENSION btree_gist;
