import { error, fail } from '@sveltejs/kit';
import type { Actions, PageServerLoad } from './$types';
import type { BackupListResponse } from '$lib/types';
import { errorMessage } from '$lib/server/api';
import { guard } from '$lib/server/guard';
import { can } from '$lib/auth/permissions';

function parseInteger(value: FormDataEntryValue | null): number | null {
	if (typeof value !== 'string' || value.trim() === '') return null;

	const parsed = Number(value);
	return Number.isInteger(parsed) ? parsed : null;
}

export const load: PageServerLoad = async ({ fetch, locals }) => {
	if (!can(locals.user, { maintenance: ['read'] })) error(403, 'You cannot view backups.');

	const res = await fetch('/api/admin/backups');
	if (!res.ok) error(res.status, 'Failed to load backups.');

	const backups: BackupListResponse = await res.json();

	return { backups, canRun: can(locals.user, { maintenance: ['run'] }) };
};

export const actions: Actions = {
	createBackup: async ({ fetch, locals }) => {
		const denied = guard(
			locals.user,
			{ maintenance: ['run'] },
			'createBackup',
			'You cannot manage backups.'
		);
		if (denied) return denied;

		const res = await fetch('/api/admin/backups', { method: 'POST' });

		if (!res.ok) {
			return fail(res.status, {
				action: 'createBackup' as const,
				error: await errorMessage(res, 'Failed to create backup.')
			});
		}

		return { action: 'createBackup' as const, success: true };
	},

	saveSettings: async ({ fetch, locals, request }) => {
		const denied = guard(
			locals.user,
			{ maintenance: ['run'] },
			'saveSettings',
			'You cannot manage backups.'
		);
		if (denied) return denied;

		const formData = await request.formData();
		const enabled = String(formData.get('enabled')) === 'true';
		const scheduleHour = parseInteger(formData.get('schedule_hour'));
		const intervalDays = parseInteger(formData.get('interval_days'));
		const retentionCount = parseInteger(formData.get('retention_count'));

		if (scheduleHour === null || scheduleHour < 0 || scheduleHour > 23) {
			return fail(400, {
				action: 'saveSettings' as const,
				error: 'Hour must be a whole number between 0 and 23.'
			});
		}

		if (intervalDays === null || intervalDays < 1 || intervalDays > 365) {
			return fail(400, {
				action: 'saveSettings' as const,
				error: 'Interval must be a whole number between 1 and 365 days.'
			});
		}

		if (retentionCount === null || retentionCount < 1 || retentionCount > 50) {
			return fail(400, {
				action: 'saveSettings' as const,
				error: 'Retention must be a whole number between 1 and 50 backups.'
			});
		}

		const res = await fetch('/api/admin/backups/settings', {
			method: 'PUT',
			headers: { 'content-type': 'application/json' },
			body: JSON.stringify({
				enabled,
				schedule_hour: scheduleHour,
				interval_days: intervalDays,
				retention_count: retentionCount
			})
		});

		if (!res.ok) {
			return fail(res.status, {
				action: 'saveSettings' as const,
				error: await errorMessage(res, 'Failed to save backup settings.')
			});
		}

		return { action: 'saveSettings' as const, success: true };
	},

	deleteBackup: async ({ fetch, locals, request }) => {
		const denied = guard(
			locals.user,
			{ maintenance: ['run'] },
			'deleteBackup',
			'You cannot manage backups.'
		);
		if (denied) return denied;

		const formData = await request.formData();
		const filename = String(formData.get('filename') ?? '');

		if (!filename) {
			return fail(400, { action: 'deleteBackup' as const, error: 'Missing backup filename.' });
		}

		const res = await fetch(`/api/admin/backups/${encodeURIComponent(filename)}`, {
			method: 'DELETE'
		});

		if (!res.ok) {
			return fail(res.status, {
				action: 'deleteBackup' as const,
				error: await errorMessage(res, 'Failed to delete backup.')
			});
		}

		return { action: 'deleteBackup' as const, success: true };
	},

	restoreBackup: async ({ fetch, locals, request }) => {
		const denied = guard(
			locals.user,
			{ maintenance: ['run'] },
			'restoreBackup',
			'You cannot manage backups.'
		);
		if (denied) return denied;

		const formData = await request.formData();
		const filename = String(formData.get('filename') ?? '');

		if (!filename) {
			return fail(400, { action: 'restoreBackup' as const, error: 'Missing backup filename.' });
		}

		const res = await fetch(`/api/admin/backups/${encodeURIComponent(filename)}/restore`, {
			method: 'POST'
		});

		if (!res.ok) {
			return fail(res.status, {
				action: 'restoreBackup' as const,
				error: await errorMessage(res, 'Failed to stage restore.')
			});
		}

		return { action: 'restoreBackup' as const, success: true };
	},

	cancelRestore: async ({ fetch, locals }) => {
		const denied = guard(
			locals.user,
			{ maintenance: ['run'] },
			'cancelRestore',
			'You cannot manage backups.'
		);
		if (denied) return denied;

		const res = await fetch('/api/admin/backups/restore', { method: 'DELETE' });

		if (!res.ok) {
			return fail(res.status, {
				action: 'cancelRestore' as const,
				error: await errorMessage(res, 'Failed to cancel staged restore.')
			});
		}

		return { action: 'cancelRestore' as const, success: true };
	}
};
