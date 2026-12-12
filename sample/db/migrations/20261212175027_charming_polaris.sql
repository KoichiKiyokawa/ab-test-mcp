CREATE TABLE `ab_test_assignments` (
	`experiment_id` text NOT NULL,
	`user_id` text NOT NULL,
	`actual_group` integer NOT NULL,
	`assigned_at` integer NOT NULL,
	PRIMARY KEY(`experiment_id`, `user_id`),
	FOREIGN KEY (`experiment_id`) REFERENCES `ab_test_experiments`(`experiment_id`) ON UPDATE no action ON DELETE no action
);
--> statement-breakpoint
CREATE TABLE `ab_test_experiments` (
	`experiment_id` text PRIMARY KEY NOT NULL,
	`placement` text NOT NULL,
	`salt` text NOT NULL,
	`group_count` integer NOT NULL,
	`active` integer DEFAULT false NOT NULL,
	`starts_at` integer NOT NULL,
	`ends_at` integer,
	CONSTRAINT "ab_test_experiments_salt_hex" CHECK(length("ab_test_experiments"."salt") = 32 AND "ab_test_experiments"."salt" NOT GLOB '*[^0-9a-fA-F]*'),
	CONSTRAINT "ab_test_experiments_group_count" CHECK("ab_test_experiments"."group_count" BETWEEN 2 AND 10000),
	CONSTRAINT "ab_test_experiments_dates" CHECK("ab_test_experiments"."ends_at" IS NULL OR "ab_test_experiments"."ends_at" > "ab_test_experiments"."starts_at")
);
--> statement-breakpoint
CREATE UNIQUE INDEX `ab_test_experiments_active_placement` ON `ab_test_experiments` (`placement`) WHERE "ab_test_experiments"."active" = 1;