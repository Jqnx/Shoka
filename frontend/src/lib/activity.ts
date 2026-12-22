export const ACTIVITY_CATEGORIES = [
	'auth',
	'user',
	'library',
	'archive',
	'audio',
	'maintenance',
	'job',
	'settings'
] as const;

export type ActivityCategory = (typeof ACTIVITY_CATEGORIES)[number];

export const ACTIVITY_SEVERITIES = ['info', 'warning', 'error'] as const;

export type ActivitySeverity = (typeof ACTIVITY_SEVERITIES)[number];

export const ACTIVITY_EVENT_TYPES = [
	'auth.signed_in',
	'auth.sign_in_failed',
	'auth.signed_out',
	'auth.account_registered',
	'auth.password_changed',
	'user.created',
	'user.updated',
	'user.role_changed',
	'user.banned',
	'user.unbanned',
	'user.sessions_revoked',
	'user.password_reset',
	'user.deleted',
	'user.library_access_updated',
	'library.created',
	'library.updated',
	'library.deleted',
	'library.scan_completed',
	'library.scan_failed',
	'archive.read',
	'archive.deleted',
	'audio.listened',
	'maintenance.covers',
	'maintenance.phashes',
	'maintenance.backup_created',
	'maintenance.backup_failed',
	'maintenance.backup_deleted',
	'maintenance.backup_restore_staged',
	'maintenance.backup_restored',
	'job.failed',
	'settings.signup_changed'
] as const;

export type ActivityEventType = (typeof ACTIVITY_EVENT_TYPES)[number];

export const ACTIVITY_CATEGORY_LABELS: Record<ActivityCategory, string> = {
	auth: 'Authentication',
	user: 'Users',
	library: 'Libraries',
	archive: 'Archives',
	audio: 'Audio',
	maintenance: 'Maintenance',
	job: 'Jobs',
	settings: 'Settings'
};

export const ACTIVITY_SEVERITY_LABELS: Record<ActivitySeverity, string> = {
	info: 'Info',
	warning: 'Warning',
	error: 'Error'
};

export const ACTIVITY_RANGES = ['all', '24h', '7d', '30d'] as const;

export type ActivityRange = (typeof ACTIVITY_RANGES)[number];

export const ACTIVITY_RANGE_LABELS: Record<ActivityRange, string> = {
	all: 'Any time',
	'24h': 'Last 24 hours',
	'7d': 'Last 7 days',
	'30d': 'Last 30 days'
};

export function activityRangeSince(range: ActivityRange, now = Date.now()): string | null {
	const hours: Partial<Record<ActivityRange, number>> = {
		'24h': 24,
		'7d': 24 * 7,
		'30d': 24 * 30
	};
	const span = hours[range];

	return span ? new Date(now - span * 60 * 60 * 1000).toISOString() : null;
}

export type ActivityEntry = {
	id: number;
	created_at: string;
	severity: ActivitySeverity;
	category: ActivityCategory;
	event_type: ActivityEventType;
	message: string;
	user_id: string | null;
	actor_name: string;
};

export type ActivityPage = {
	entries: ActivityEntry[];
	total: number;
	limit: number;
	offset: number;
};
