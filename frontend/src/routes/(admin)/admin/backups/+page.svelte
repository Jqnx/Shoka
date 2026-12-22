<script lang="ts">
	import { enhance } from '$app/forms';
	import { invalidateAll } from '$app/navigation';
	import type { ActionResult } from '@sveltejs/kit';
	import * as AlertDialog from '$lib/components/ui/alert-dialog/index.js';
	import { Button } from '$lib/components/ui/button/index.js';
	import * as Card from '$lib/components/ui/card/index.js';
	import * as Field from '$lib/components/ui/field/index.js';
	import { Input } from '$lib/components/ui/input/index.js';
	import * as Select from '$lib/components/ui/select/index.js';
	import { Switch } from '$lib/components/ui/switch/index.js';
	import { errorMessage } from '$lib/api';
	import type { BackupInfo } from '$lib/types';
	import { toast } from 'svelte-sonner';
	import {
		ArchiveRestore,
		DatabaseBackup,
		Download,
		Loader2,
		RefreshCw,
		Trash2,
		Upload
	} from '@lucide/svelte';

	let { data, form } = $props();

	// svelte-ignore state_referenced_locally
	let enabled = $state(data.backups.settings.enabled);
	// svelte-ignore state_referenced_locally
	let scheduleHour = $state(String(data.backups.settings.schedule_hour));
	// svelte-ignore state_referenced_locally
	let intervalDays = $state<number | null>(data.backups.settings.interval_days);
	// svelte-ignore state_referenced_locally
	let retentionCount = $state<number | null>(data.backups.settings.retention_count);
	let pendingAction = $state<string | null>(null);
	let uploadPending = $state(false);
	let uploadError = $state<string | null>(null);
	let localFormError = $state<string | null>(null);
	let formErrorDismissed = $state(false);
	let fileInput = $state<HTMLInputElement | null>(null);
	let restoreTarget = $state<BackupInfo | null>(null);
	let deleteTarget = $state<BackupInfo | null>(null);
	let restoreError = $state<string | null>(null);
	let deleteError = $state<string | null>(null);

	const HOUR_OPTIONS = Array.from({ length: 24 }, (_, hour) => String(hour));

	const pendingRestore = $derived(data.backups.pending_restore);
	const backups = $derived(data.backups.backups);
	const hourLabel = $derived(formatHour(scheduleHour));

	const SUCCESS_MESSAGES: Record<string, string> = {
		createBackup: 'Backup created.',
		saveSettings: 'Backup settings saved.',
		deleteBackup: 'Backup deleted.',
		restoreBackup: 'Restore staged. Restart Shoka to apply it.',
		cancelRestore: 'Staged restore cancelled.'
	};

	function isDialogAction(action: unknown) {
		return action === 'restoreBackup' || action === 'deleteBackup';
	}

	const formError = $derived(
		localFormError ??
			(pendingAction === null &&
			!formErrorDismissed &&
			form &&
			'error' in form &&
			!isDialogAction(form.action)
				? form.error
				: undefined)
	);
	const busy = $derived(pendingAction !== null || uploadPending);

	function notifySuccess(result: ActionResult) {
		if (result.type !== 'success' || !result.data?.success) return;

		const action = typeof result.data.action === 'string' ? result.data.action : '';
		toast.success(SUCCESS_MESSAGES[action] ?? 'Done.');
	}

	function actionError(result: ActionResult, fallback: string) {
		if (result.type === 'failure') {
			const data = result.data as { error?: unknown } | undefined;
			if (data && typeof data.error === 'string') return data.error;
		}

		if (result.type === 'error') return result.error?.message ?? fallback;

		return fallback;
	}

	function formatSize(bytes: number) {
		if (bytes < 1024) return `${bytes} B`;
		if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KiB`;

		return `${(bytes / (1024 * 1024)).toFixed(1)} MiB`;
	}

	function formatDate(value: string) {
		return new Date(value).toLocaleString(undefined, {
			dateStyle: 'medium',
			timeStyle: 'short'
		});
	}

	function formatHour(value: string) {
		return `${value.padStart(2, '0')}:00`;
	}

	async function uploadRestore(event: SubmitEvent) {
		event.preventDefault();
		uploadError = null;
		localFormError = null;
		formErrorDismissed = true;

		const file = fileInput?.files?.[0];
		if (!file) {
			uploadError = 'Choose a backup archive to upload.';

			return;
		}

		uploadPending = true;

		try {
			const body = new FormData();
			body.append('file', file);

			const res = await fetch('/api/admin/backups/restore', {
				method: 'POST',
				body,
				credentials: 'same-origin'
			});

			if (!res.ok) {
				uploadError = await errorMessage(res, 'Failed to upload and stage restore.');

				return;
			}

			if (fileInput) fileInput.value = '';
			localFormError = null;
			formErrorDismissed = true;
			toast.success(SUCCESS_MESSAGES.restoreBackup);
			await invalidateAll().catch(() => undefined);
		} catch {
			uploadError = 'Failed to upload and stage restore.';
		} finally {
			uploadPending = false;
		}
	}
</script>

<svelte:head>
	<title>Backups | Shoka Admin</title>
</svelte:head>

<div class="p-4 sm:p-6">
	<div>
		<h1 class="flex items-center gap-2 text-2xl font-bold tracking-tight">
			<DatabaseBackup class="size-5" aria-hidden="true" />
			Backups
		</h1>
	</div>

	{#if formError}
		<p class="mt-4 text-sm text-destructive" role="alert">{formError}</p>
	{/if}

	{#if pendingRestore}
		<Card.Root class="mt-6">
			<Card.Header>
				<Card.Title class="flex items-center gap-2">
					<ArchiveRestore class="size-4 text-muted-foreground" aria-hidden="true" />
					Restore pending
				</Card.Title>
				<Card.Description>A staged restore will be applied on the next restart.</Card.Description>
			</Card.Header>
			<Card.Content class="flex flex-col gap-3 text-sm">
				<p>
					<span class="font-medium">{pendingRestore.filename}</span> was staged
					{formatDate(pendingRestore.staged_at)}.
				</p>
				<p class="text-muted-foreground">
					Restarting Shoka applies it. The current database, config, and avatars are backed up
					automatically first; library files are not touched.
				</p>
				<form
					method="POST"
					action="?/cancelRestore"
					use:enhance={() => {
						pendingAction = 'cancelRestore';
						uploadError = null;
						localFormError = null;
						formErrorDismissed = false;
						return async ({ result, update }) => {
							try {
								if (result.type === 'error') {
									localFormError = actionError(result, 'Failed to cancel staged restore.');

									return;
								}

								localFormError = null;
								await update();
								notifySuccess(result);
							} finally {
								pendingAction = null;
							}
						};
					}}
				>
					<Button type="submit" variant="outline" size="sm" disabled={!data.canRun || busy}>
						{#if pendingAction === 'cancelRestore'}
							<Loader2 data-icon="inline-start" class="animate-spin" />
						{/if}
						Cancel staged restore
					</Button>
				</form>
			</Card.Content>
		</Card.Root>
	{/if}

	<Card.Root class="mt-6">
		<Card.Header>
			<Card.Title>Back up now</Card.Title>
		</Card.Header>
		<Card.Content class="flex flex-col gap-4">
			<form
				method="POST"
				action="?/createBackup"
				use:enhance={() => {
					pendingAction = 'createBackup';
					uploadError = null;
					localFormError = null;
					formErrorDismissed = false;
					return async ({ result, update }) => {
						try {
							if (result.type === 'error') {
								localFormError = actionError(result, 'Failed to create backup.');

								return;
							}

							localFormError = null;
							await update();
							notifySuccess(result);
						} finally {
							pendingAction = null;
						}
					};
				}}
			>
				<Button type="submit" disabled={!data.canRun || busy}>
					{#if pendingAction === 'createBackup'}
						<Loader2 data-icon="inline-start" class="animate-spin" />
					{:else}
						<RefreshCw data-icon="inline-start" />
					{/if}
					Back up now
				</Button>
			</form>

			<form onsubmit={uploadRestore} class="flex flex-col gap-2">
				<Field.FieldGroup class="gap-2">
					<Field.Field>
						<Field.FieldLabel for="restore-file">Upload backup archive</Field.FieldLabel>
						<div class="flex flex-col gap-2 sm:flex-row sm:items-center">
							<Input
								bind:ref={fileInput}
								id="restore-file"
								name="file"
								type="file"
								accept=".tar.gz,application/gzip"
								class="flex-1"
								disabled={!data.canRun || busy}
								onchange={() => (uploadError = null)}
							/>
							<Button
								type="submit"
								variant="outline"
								class="w-full sm:w-auto"
								disabled={!data.canRun || busy}
							>
								{#if uploadPending}
									<Loader2 data-icon="inline-start" class="animate-spin" />
								{:else}
									<Upload data-icon="inline-start" />
								{/if}
								Upload &amp; stage restore
							</Button>
						</div>
						<Field.FieldDescription>Maximum 512 MiB compressed.</Field.FieldDescription>
					</Field.Field>
				</Field.FieldGroup>
				{#if uploadError}
					<p class="text-sm text-destructive" role="alert">{uploadError}</p>
				{/if}
			</form>
		</Card.Content>
	</Card.Root>

	<Card.Root class="mt-6">
		<Card.Header>
			<Card.Title>Scheduled backups</Card.Title>
		</Card.Header>
		<Card.Content>
			<form
				method="POST"
				action="?/saveSettings"
				use:enhance={() => {
					pendingAction = 'saveSettings';
					uploadError = null;
					localFormError = null;
					formErrorDismissed = false;
					return async ({ result, update }) => {
						try {
							if (result.type === 'error') {
								localFormError = actionError(result, 'Failed to save backup settings.');

								return;
							}

							localFormError = null;
							await update({ reset: false });
							notifySuccess(result);
						} finally {
							pendingAction = null;
						}
					};
				}}
				class="flex flex-col gap-4"
			>
				<Field.FieldGroup>
					<Field.Field orientation="horizontal">
						<Switch id="backup-enabled" bind:checked={enabled} disabled={!data.canRun || busy} />
						<input type="hidden" name="enabled" value={String(enabled)} />
						<Field.FieldLabel for="backup-enabled">Enable scheduled backups</Field.FieldLabel>
					</Field.Field>

					<Field.FieldGroup class="gap-5 sm:flex-row sm:items-start">
						<Field.Field class="flex-1">
							<Field.FieldLabel for="backup-hour">Hour (UTC)</Field.FieldLabel>
							<Select.Root
								type="single"
								name="schedule_hour"
								bind:value={scheduleHour}
								disabled={!data.canRun || busy}
							>
								<Select.Trigger id="backup-hour" class="w-full">
									{hourLabel}
								</Select.Trigger>
								<Select.Content>
									<Select.Group>
										{#each HOUR_OPTIONS as hour (hour)}
											<Select.Item value={hour} label={formatHour(hour)}>
												{formatHour(hour)}
											</Select.Item>
										{/each}
									</Select.Group>
								</Select.Content>
							</Select.Root>
							<Field.FieldDescription>24-hour UTC time.</Field.FieldDescription>
						</Field.Field>
						<Field.Field class="flex-1">
							<Field.FieldLabel for="backup-interval">Frequency (in days)</Field.FieldLabel>
							<Input
								id="backup-interval"
								name="interval_days"
								type="number"
								min="1"
								max="365"
								bind:value={intervalDays}
								disabled={!data.canRun || busy}
							/>
							<Field.FieldDescription>1 = daily, 7 = weekly.</Field.FieldDescription>
						</Field.Field>
						<Field.Field class="flex-1">
							<Field.FieldLabel for="backup-retention">Retention</Field.FieldLabel>
							<Input
								id="backup-retention"
								name="retention_count"
								type="number"
								min="1"
								max="50"
								bind:value={retentionCount}
								disabled={!data.canRun || busy}
							/>
							<Field.FieldDescription>Amount of backups to keep.</Field.FieldDescription>
						</Field.Field>
					</Field.FieldGroup>
				</Field.FieldGroup>

				<div class="flex justify-end">
					<Button type="submit" disabled={!data.canRun || busy}>
						{#if pendingAction === 'saveSettings'}
							<Loader2 data-icon="inline-start" class="animate-spin" />
						{/if}
						Save settings
					</Button>
				</div>
			</form>
		</Card.Content>
	</Card.Root>

	<Card.Root class="mt-6">
		<Card.Header>
			<Card.Title>Stored backups</Card.Title>
			<Card.Description>
				{backups.length}
				{backups.length === 1 ? 'backup' : 'backups'}.
			</Card.Description>
		</Card.Header>
		<Card.Content>
			{#if backups.length === 0}
				<p class="text-sm text-muted-foreground">No backups yet.</p>
			{:else}
				<div class="flex flex-col gap-3">
					{#each backups as backup (backup.filename)}
						<div
							class="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-border p-4"
						>
							<div class="min-w-0">
								<p class="truncate font-medium">{backup.filename}</p>
								<p class="mt-0.5 text-xs text-muted-foreground">
									{formatSize(backup.size_bytes)} · {formatDate(backup.created_at)}
								</p>
							</div>
							<div class="flex flex-wrap items-center gap-2">
								<Button
									variant="outline"
									size="sm"
									href={`/api/admin/backups/${encodeURIComponent(backup.filename)}`}
									download
									aria-label={`Download ${backup.filename}`}
								>
									<Download data-icon="inline-start" />
									Download
								</Button>
								<Button
									variant="outline"
									size="sm"
									disabled={!data.canRun || busy}
									aria-label={`Restore ${backup.filename}`}
									onclick={() => {
										restoreTarget = backup;
										restoreError = null;
									}}
								>
									<ArchiveRestore data-icon="inline-start" />
									Restore
								</Button>
								<Button
									variant="outline"
									size="sm"
									disabled={!data.canRun || busy}
									aria-label={`Delete ${backup.filename}`}
									onclick={() => {
										deleteTarget = backup;
										deleteError = null;
									}}
								>
									<Trash2 data-icon="inline-start" />
									Delete
								</Button>
							</div>
						</div>
					{/each}
				</div>
			{/if}
		</Card.Content>
	</Card.Root>
</div>

<AlertDialog.Root
	open={restoreTarget !== null}
	onOpenChange={(open) => {
		if (!open) {
			if (pendingAction !== null) return;

			restoreTarget = null;
			restoreError = null;
		}
	}}
>
	<AlertDialog.Content
		onEscapeKeydown={(event) => {
			if (busy) event.preventDefault();
		}}
	>
		<AlertDialog.Header>
			<AlertDialog.Title>Restore {restoreTarget?.filename}?</AlertDialog.Title>
			<AlertDialog.Description>
				This replaces the database, config.yaml, and avatars on the next restart. Current state is
				backed up automatically first; library files are not touched.
			</AlertDialog.Description>
		</AlertDialog.Header>
		<form
			method="POST"
			action="?/restoreBackup"
			use:enhance={() => {
				pendingAction = 'restoreBackup';
				uploadError = null;
				restoreError = null;
				localFormError = null;
				formErrorDismissed = true;
				return async ({ result, update }) => {
					try {
						if (result.type === 'error') {
							const message = actionError(result, 'Failed to stage restore.');
							restoreError = message;

							if (restoreTarget === null) localFormError = message;

							return;
						}

						await update();
						notifySuccess(result);

						if (result.type === 'success' && result.data?.success) {
							restoreTarget = null;
							restoreError = null;
							localFormError = null;
						} else {
							restoreError = actionError(result, 'Failed to stage restore.');
						}
					} finally {
						pendingAction = null;
					}
				};
			}}
			class="flex flex-col gap-4"
		>
			<input type="hidden" name="filename" value={restoreTarget?.filename ?? ''} />
			{#if restoreError}
				<p class="text-sm text-destructive" role="alert">{restoreError}</p>
			{/if}
			<AlertDialog.Footer>
				<Button
					type="button"
					variant="outline"
					disabled={busy}
					onclick={() => {
						restoreTarget = null;
						restoreError = null;
					}}
				>
					Cancel
				</Button>
				<Button type="submit" disabled={!data.canRun || busy}>Restore on restart</Button>
			</AlertDialog.Footer>
		</form>
	</AlertDialog.Content>
</AlertDialog.Root>

<AlertDialog.Root
	open={deleteTarget !== null}
	onOpenChange={(open) => {
		if (!open) {
			if (pendingAction !== null) return;

			deleteTarget = null;
			deleteError = null;
		}
	}}
>
	<AlertDialog.Content
		onEscapeKeydown={(event) => {
			if (busy) event.preventDefault();
		}}
	>
		<AlertDialog.Header>
			<AlertDialog.Title>Delete {deleteTarget?.filename}?</AlertDialog.Title>
			<AlertDialog.Description>
				This removes the backup archive from disk. It cannot be undone.
			</AlertDialog.Description>
		</AlertDialog.Header>
		<form
			method="POST"
			action="?/deleteBackup"
			use:enhance={() => {
				pendingAction = 'deleteBackup';
				uploadError = null;
				deleteError = null;
				localFormError = null;
				formErrorDismissed = true;
				return async ({ result, update }) => {
					try {
						if (result.type === 'error') {
							const message = actionError(result, 'Failed to delete backup.');
							deleteError = message;

							if (deleteTarget === null) localFormError = message;

							return;
						}

						await update();
						notifySuccess(result);

						if (result.type === 'success' && result.data?.success) {
							deleteTarget = null;
							deleteError = null;
							localFormError = null;
						} else {
							deleteError = actionError(result, 'Failed to delete backup.');
						}
					} finally {
						pendingAction = null;
					}
				};
			}}
			class="flex flex-col gap-4"
		>
			<input type="hidden" name="filename" value={deleteTarget?.filename ?? ''} />
			{#if deleteError}
				<p class="text-sm text-destructive" role="alert">{deleteError}</p>
			{/if}
			<AlertDialog.Footer>
				<Button
					type="button"
					variant="outline"
					disabled={busy}
					onclick={() => {
						deleteTarget = null;
						deleteError = null;
					}}
				>
					Cancel
				</Button>
				<Button type="submit" variant="destructive" disabled={!data.canRun || busy}>
					Delete backup
				</Button>
			</AlertDialog.Footer>
		</form>
	</AlertDialog.Content>
</AlertDialog.Root>
