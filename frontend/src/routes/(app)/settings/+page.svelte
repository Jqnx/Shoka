<script lang="ts">
	import * as Tabs from '$lib/components/ui/tabs/index.js';
	import * as AlertDialog from '$lib/components/ui/alert-dialog/index.js';
	import * as Card from '$lib/components/ui/card/index.js';
	import * as Dialog from '$lib/components/ui/dialog/index.js';
	import * as Field from '$lib/components/ui/field/index.js';
	import * as Form from '$lib/components/ui/form/index.js';
	import * as Select from '$lib/components/ui/select/index.js';
	import { Input } from '$lib/components/ui/input/index.js';
	import { Button } from '$lib/components/ui/button/index.js';
	import { Badge } from '$lib/components/ui/badge/index.js';
	import { Checkbox } from '$lib/components/ui/checkbox/index.js';
	import { Separator } from '$lib/components/ui/separator/index.js';
	import { Plus } from '@lucide/svelte';
	import { onMount } from 'svelte';
	import { enhance } from '$app/forms';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { superForm } from 'sveltekit-superforms';
	import { zod4Client } from 'sveltekit-superforms/adapters';
	import { profileSchema } from '$lib/schemas/profile';
	import { changePasswordSchema } from '$lib/schemas/change-password';
	import { API_KEY_EXPIRY_VALUES, type ApiKeyExpiry } from '$lib/schemas/api-key';
	import { afterNavigate, invalidateAll, replaceState } from '$app/navigation';
	import ThemePreviewCard from '$lib/components/theme/ThemePreviewCard.svelte';
	import ThemeEditorDialog from '$lib/components/theme/ThemeEditorDialog.svelte';
	import AvatarCard from '$lib/components/settings/AvatarCard.svelte';
	import SecuritySettings from '$lib/components/settings/SecuritySettings.svelte';
	import { theme as themeController } from '$lib/themes/theme.svelte';
	import { DEFAULT_THEME_ID } from '$lib/themes/presets';
	import type { Theme } from '$lib/themes/types';
	import type { ApiKey, CreatedApiKey } from '$lib/types';

	let { data, form } = $props();

	type SettingsTab = 'account' | 'appearance' | 'api-keys' | 'security';

	function tabFromUrl(): SettingsTab {
		const value = page.url.searchParams.get('tab');
		return value === 'appearance' || value === 'api-keys' || value === 'security'
			? value
			: 'account';
	}

	// replaceState updates page.state, not page.url, so a tab clicked in this
	// session must be read back from state - the URL still describes the
	// page that was rendered.
	function currentTab(): SettingsTab {
		const stored = page.state?.tab;

		return stored === 'account' ||
			stored === 'appearance' ||
			stored === 'api-keys' ||
			stored === 'security'
			? stored
			: tabFromUrl();
	}

	// Seed from the action result for the no-JavaScript POST path.
	// svelte-ignore state_referenced_locally
	const hasActionResult =
		form && (form.action === 'createApiKey' || form.action === 'revokeApiKey');

	// The tab lives in the URL so reloads, bookmarks, and returning from a
	// work keep the address bar naming what is visible. Render Account first
	// so the no-JavaScript fallback keeps the Account forms reachable; the
	// URL-selected tab is applied after the client router is initialized.
	let tab = $state<SettingsTab>('account');
	let actionResultTabApplied = false;

	// afterNavigate fires for real navigations (including Back/Forward) but not
	// for the replaceState used by tab clicks, so re-reading here keeps the
	// visible tab aligned with the URL without undoing a tab switch.
	afterNavigate(() => {
		if (hasActionResult && !actionResultTabApplied) {
			actionResultTabApplied = true;
			tab = 'api-keys';
			// Router starts immediately after afterNavigate callbacks finish;
			// defer replaceState so the action URL is normalized safely.
			queueMicrotask(() => writeTabToUrl('api-keys'));
			return;
		}
		tab = currentTab();
	});

	function writeTabToUrl(value: SettingsTab) {
		const params = new URLSearchParams(page.url.searchParams);
		for (const key of [...params.keys()]) {
			if (key.startsWith('/')) params.delete(key);
		}
		if (value === 'account') params.delete('tab');
		else params.set('tab', value);

		const query = params.toString();
		replaceState(resolve(query ? `/settings?${query}` : '/settings'), { tab: value });
	}

	function setTab(next: string) {
		const value: SettingsTab =
			next === 'appearance' || next === 'api-keys' || next === 'security' ? next : 'account';
		tab = value;
		writeTabToUrl(value);
	}

	// --- API keys ---
	const apiKeyExpiryLabels: Record<ApiKeyExpiry, string> = {
		'30': '30 days',
		'60': '60 days',
		'90': '90 days',
		never: 'Do not expire'
	};
	const apiKeyExpiryOptions = API_KEY_EXPIRY_VALUES.map((value) => ({
		value,
		label: apiKeyExpiryLabels[value]
	}));
	const apiOrigin = $derived(page.url.origin);

	let copiedKey = $state<string | null>(null);
	let copyError = $state(false);
	let creatingKey = $state(false);
	let createRequestId = 0;
	let revokingId = $state<string | null>(null);
	let revokeTarget = $state<ApiKey | null>(null);
	let revokeDialogOpen = $state(false);
	let revokeSuccess = $state<string | null>(null);
	let apiKeyName = $state('');
	let apiKeyRead = $state(true);
	let apiKeyWrite = $state(false);
	let apiKeyExpiry = $state<ApiKeyExpiry>('never');
	// svelte-ignore state_referenced_locally
	let createError = $state<string | null>(
		form && form.action === 'createApiKey' && 'error' in form ? (form.error ?? null) : null
	);
	// svelte-ignore state_referenced_locally
	let revokeError = $state<string | null>(
		form && form.action === 'revokeApiKey' && 'error' in form ? (form.error ?? null) : null
	);

	function isCreatedKey(value: unknown): value is CreatedApiKey & { action: 'createApiKey' } {
		return (
			typeof value === 'object' &&
			value !== null &&
			'action' in value &&
			value.action === 'createApiKey' &&
			'key' in value &&
			typeof value.key === 'string'
		);
	}

	// Seed from the action result for the no-JavaScript POST path.
	// svelte-ignore state_referenced_locally
	let createdKey = $state<CreatedApiKey | null>(isCreatedKey(form) ? form : null);
	let createDialogOpen = $state(false);

	onMount(() => {
		if (createdKey || createError) createDialogOpen = true;
	});

	function resetCreateForm() {
		apiKeyName = '';
		apiKeyRead = true;
		apiKeyWrite = false;
		apiKeyExpiry = 'never';
		createError = null;
	}

	function handleCreateDialogOpenChange(open: boolean) {
		if (!open) {
			if (creatingKey && !createdKey) createDialogOpen = true;
			return;
		}
		resetCreateForm();
		createdKey = null;
		copiedKey = null;
		copyError = false;
		revokeSuccess = null;
	}

	function handleCreateDialogOpenChangeComplete(open: boolean) {
		if (open) return;
		createdKey = null;
		copiedKey = null;
		copyError = false;
		createError = null;
	}

	function closeCreateDialog() {
		createDialogOpen = false;
	}

	function openRevokeDialog(key: ApiKey) {
		revokeSuccess = null;
		revokeTarget = key;
		revokeDialogOpen = true;
	}

	function closeRevokeDialog() {
		if (revokingId !== null) return;
		revokeDialogOpen = false;
	}

	function handleRevokeDialogOpenChange(open: boolean) {
		if (!open && revokingId !== null) {
			revokeDialogOpen = true;
		}
	}

	function handleRevokeDialogOpenChangeComplete(open: boolean) {
		if (open) return;
		revokeTarget = null;
		if (revokeSuccess) document.getElementById('api-key-revoke-status')?.focus();
	}

	function setApiKeyExpiry(value: string) {
		apiKeyExpiry = value as ApiKeyExpiry;
	}

	async function copyKey(key: string) {
		copiedKey = null;
		copyError = false;

		try {
			if (!navigator.clipboard?.writeText) {
				throw new Error('Clipboard API unavailable');
			}
			await navigator.clipboard.writeText(key);
			copiedKey = key;
		} catch {
			copyError = true;
		}
	}

	function formatDate(value: string) {
		return new Date(value).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' });
	}

	function isExpired(expiresAt: string | null) {
		return expiresAt !== null && new Date(expiresAt).getTime() <= Date.now();
	}

	// --- Account: profile form ---
	let profileSaved = $state(false);
	// svelte-ignore state_referenced_locally
	const profile = superForm(data.profileForm, {
		id: 'profile',
		validators: zod4Client(profileSchema),
		resetForm: false,
		onSubmit: () => {
			profileSaved = false;
		},
		onUpdated: ({ form }) => {
			profileSaved = form.valid;
		}
	});
	const { form: profileData, enhance: profileEnhance, submitting: profileSubmitting } = profile;

	// --- Account: password form ---
	let passwordSaved = $state(false);
	// svelte-ignore state_referenced_locally
	const password = superForm(data.passwordForm, {
		id: 'password',
		validators: zod4Client(changePasswordSchema),
		onSubmit: () => {
			passwordSaved = false;
		},
		onUpdated: ({ form }) => {
			passwordSaved = form.valid;
		}
	});
	const { form: passwordData, enhance: passwordEnhance, submitting: passwordSubmitting } = password;

	let accountReloads = $state(0);

	// API key actions reload page data, which re-seeds both superforms and
	// would discard whatever was typed in the Account tab. Snapshot and
	// restore them across the reload while the Account fields are locked.
	async function preservingEdits(reload: () => Promise<void>) {
		const profileEdit = { ...$profileData };
		const passwordEdit = { ...$passwordData };

		accountReloads += 1;

		try {
			await reload();
			$profileData = profileEdit;
			$passwordData = passwordEdit;
		} finally {
			accountReloads -= 1;
		}
	}

	async function updateKeepingEdits(
		update: (options?: { reset?: boolean; invalidateAll?: boolean }) => Promise<void>,
		options?: { reset?: boolean }
	) {
		await preservingEdits(() => update(options));
	}

	// --- Appearance ---
	const activeId = $derived(themeController.active?.id ?? data.theme.id);

	let editorOpen = $state(false);
	// svelte-ignore state_referenced_locally
	let editorSeed = $state<Theme>(data.theme);
	let editorEditingId = $state<string | undefined>(undefined);
	// Bumped on every open so the editor remounts with fresh state from `seed`.
	let editorNonce = $state(0);

	function openEditor(seed: Theme, editingId: string | undefined) {
		editorSeed = seed;
		editorEditingId = editingId;
		editorNonce += 1;
		editorOpen = true;
	}

	async function post(action: string, body: Record<string, string>): Promise<boolean> {
		const fd = new FormData();
		for (const [k, v] of Object.entries(body)) fd.set(k, v);
		const res = await fetch(action, {
			method: 'POST',
			headers: { 'x-sveltekit-action': 'true' },
			body: fd
		});
		return res.ok;
	}

	function selectTheme(t: Theme) {
		if (t.id === activeId) return;
		void themeController.select(t, () => post('?/selectTheme', { themeId: t.id }));
	}

	function newTheme() {
		openEditor(themeController.active ?? data.theme, undefined);
	}

	function editTheme(t: Theme) {
		openEditor(t, t.id.replace(/^custom:/, ''));
	}

	function duplicateTheme(t: Theme) {
		openEditor(t, undefined);
	}

	async function deleteTheme(t: Theme) {
		if (!confirm(`Delete "${t.name}"?`)) return;
		const ok = await post('?/deleteTheme', { id: t.id.replace(/^custom:/, '') });
		if (!ok) return;
		if (themeController.active?.id === t.id) {
			const fallback = data.presetThemes.find((p) => p.id === DEFAULT_THEME_ID);
			if (fallback) themeController.apply(fallback);
		}
		await invalidateAll();
	}
</script>

<svelte:head>
	<title>Settings | Shoka</title>
</svelte:head>

<div class="mx-auto max-w-4xl p-4 sm:p-6">
	<div class="settings-app">
		<Tabs.Root bind:value={tab} onValueChange={setTab} class="gap-6">
			<Tabs.List class="settings-js-only self-center">
				<Tabs.Trigger value="account">Account</Tabs.Trigger>
				<Tabs.Trigger value="appearance">Appearance</Tabs.Trigger>
				<Tabs.Trigger value="api-keys">API keys</Tabs.Trigger>
				<Tabs.Trigger value="security">Security</Tabs.Trigger>
			</Tabs.List>

			<Tabs.Content value="account">
				<h1 class="text-2xl font-bold tracking-tight">Account</h1>
				<p class="mt-1 text-sm text-muted-foreground">Manage your account details.</p>

				<AvatarCard user={data.user} />

				<Card.Root class="mt-6">
					<form class="contents" method="POST" action="?/updateProfile" use:profileEnhance>
						<Card.Header>
							<Card.Title>Profile</Card.Title>
							<Card.Description>Your display name and username.</Card.Description>
						</Card.Header>
						<Card.Content>
							<Form.Field form={profile} name="name">
								<Form.Control>
									{#snippet children({ props })}
										<Form.Label>Name</Form.Label>
										<Input
											{...props}
											bind:value={$profileData.name}
											disabled={accountReloads > 0}
										/>
									{/snippet}
								</Form.Control>
								<Form.FieldErrors />
							</Form.Field>
							<Form.Field form={profile} name="username">
								<Form.Control>
									{#snippet children({ props })}
										<Form.Label>Username</Form.Label>
										<Input
											{...props}
											bind:value={$profileData.username}
											disabled={accountReloads > 0}
										/>
									{/snippet}
								</Form.Control>
								<Form.FieldErrors />
							</Form.Field>
						</Card.Content>
						<Card.Footer class="gap-3">
							<Button type="submit" size="sm" disabled={$profileSubmitting || accountReloads > 0}>
								{$profileSubmitting ? 'Saving…' : 'Save'}
							</Button>
							{#if profileSaved}
								<p class="text-sm text-muted-foreground">Saved.</p>
							{/if}
						</Card.Footer>
					</form>
				</Card.Root>

				<Card.Root class="mt-6">
					<form class="contents" method="POST" action="?/changePassword" use:passwordEnhance>
						<Card.Header>
							<Card.Title>Change password</Card.Title>
							<Card.Description>Update the password used to sign in.</Card.Description>
						</Card.Header>
						<Card.Content>
							<Form.Field form={password} name="currentPassword">
								<Form.Control>
									{#snippet children({ props })}
										<Form.Label>Current password</Form.Label>
										<Input
											{...props}
											type="password"
											bind:value={$passwordData.currentPassword}
											disabled={accountReloads > 0}
										/>
									{/snippet}
								</Form.Control>
								<Form.FieldErrors />
							</Form.Field>
							<Form.Field form={password} name="newPassword">
								<Form.Control>
									{#snippet children({ props })}
										<Form.Label>New password</Form.Label>
										<Input
											{...props}
											type="password"
											bind:value={$passwordData.newPassword}
											disabled={accountReloads > 0}
										/>
									{/snippet}
								</Form.Control>
								<Form.FieldErrors />
							</Form.Field>
							<Form.Field form={password} name="confirmPassword">
								<Form.Control>
									{#snippet children({ props })}
										<Form.Label>Confirm new password</Form.Label>
										<Input
											{...props}
											type="password"
											bind:value={$passwordData.confirmPassword}
											disabled={accountReloads > 0}
										/>
									{/snippet}
								</Form.Control>
								<Form.FieldErrors />
							</Form.Field>
						</Card.Content>
						<Card.Footer class="gap-3">
							<Button type="submit" size="sm" disabled={$passwordSubmitting || accountReloads > 0}>
								{$passwordSubmitting ? 'Saving…' : 'Change password'}
							</Button>
							{#if passwordSaved}
								<p class="text-sm text-muted-foreground">Password changed.</p>
							{/if}
						</Card.Footer>
					</form>
				</Card.Root>
			</Tabs.Content>

			<Tabs.Content value="appearance" class="settings-js-only">
				<div class="flex items-center justify-between gap-3">
					<div>
						<h1 class="text-2xl font-bold tracking-tight">Appearance</h1>
						<p class="mt-1 text-sm text-muted-foreground">Pick a theme or build your own.</p>
					</div>
					<Button size="sm" onclick={newTheme} class="gap-1.5">
						<Plus class="size-4" />
						New theme
					</Button>
				</div>

				{#if data.customThemes.length > 0}
					<h2 class="mt-8 mb-3 text-sm font-semibold text-muted-foreground">Your themes</h2>
					<div class="grid grid-cols-2 gap-3 sm:grid-cols-3">
						{#each data.customThemes as t (t.id)}
							<ThemePreviewCard
								theme={t}
								custom
								active={t.id === activeId}
								onselect={() => selectTheme(t)}
								onedit={() => editTheme(t)}
								onduplicate={() => duplicateTheme(t)}
								ondelete={() => deleteTheme(t)}
							/>
						{/each}
					</div>
				{/if}

				<h2 class="mt-8 mb-3 text-sm font-semibold text-muted-foreground">Built-in themes</h2>
				<div class="grid grid-cols-2 gap-3 sm:grid-cols-3">
					{#each data.presetThemes as t (t.id)}
						<ThemePreviewCard
							theme={t}
							active={t.id === activeId}
							onselect={() => selectTheme(t)}
						/>
					{/each}
				</div>

				{#key editorNonce}
					<ThemeEditorDialog bind:open={editorOpen} seed={editorSeed} editingId={editorEditingId} />
				{/key}
			</Tabs.Content>

			<Tabs.Content value="api-keys" class="settings-js-only">
				<div class="flex items-center justify-between gap-3">
					<h1 class="text-2xl font-bold tracking-tight">API keys</h1>
					<Dialog.Root
						bind:open={createDialogOpen}
						onOpenChange={handleCreateDialogOpenChange}
						onOpenChangeComplete={handleCreateDialogOpenChangeComplete}
					>
						<Dialog.Trigger>
							{#snippet child({ props })}
								<Button {...props} size="sm" class="gap-1.5">
									<Plus class="size-4" />
									Create API key
								</Button>
							{/snippet}
						</Dialog.Trigger>
						<Dialog.Content
							class="max-h-[90vh] overflow-y-auto sm:max-w-2xl"
							showCloseButton={!creatingKey && !createdKey}
							onEscapeKeydown={(e) => {
								if (creatingKey || createdKey) e.preventDefault();
							}}
							onInteractOutside={(e) => {
								if (creatingKey || createdKey) e.preventDefault();
							}}
						>
							{#if createdKey}
								{@const key = createdKey}
								<Dialog.Header>
									<Dialog.Title>API key created</Dialog.Title>
									<Dialog.Description class="sr-only">
										Copy the new API key and use it as a Bearer token.
									</Dialog.Description>
								</Dialog.Header>
								<div class="flex flex-col gap-4">
									<div class="flex flex-wrap items-center gap-2">
										<Input
											readonly
											value={key.key}
											aria-label="New API key"
											class="min-w-0 flex-1 font-mono"
											onfocus={(e) => e.currentTarget.select()}
											onmouseup={(e) => {
												e.preventDefault();
												e.currentTarget.select();
											}}
											onclick={(e) => e.currentTarget.select()}
										/>
										<Button
											type="button"
											variant="outline"
											size="sm"
											onclick={() => copyKey(key.key)}
										>
											{copiedKey === key.key ? 'Copied' : 'Copy'}
										</Button>
									</div>
									{#if copyError}
										<p class="text-xs text-destructive" role="alert">
											Automatically copying failed. Click the key field to select it, then copy it
											manually.
										</p>
									{/if}
									<p class="text-xs text-muted-foreground">
										This is the only time the full key is shown. Copy it now and store it somewhere
										safe.
									</p>
									<p class="text-xs text-muted-foreground">
										{key.name} · {key.scopes.join(', ')} · Expires
										{key.expires_at ? formatDate(key.expires_at) : 'never'}
									</p>
									<Separator />
									<div class="flex flex-col gap-2">
										<h3 class="text-xs font-semibold">How to use it</h3>
										<p class="text-xs text-muted-foreground">
											Send the key in the
											<code class="text-foreground">Authorization</code> header as a Bearer token:
										</p>
										{#if key.scopes.includes('read')}
											<pre
												class="overflow-x-auto rounded-md border bg-muted px-2.5 py-1.5 font-mono text-xs"><code
													>curl -H "Authorization: Bearer &lt;key&gt;" "{apiOrigin}/api/archives"</code
												></pre>
										{:else}
											<pre
												class="overflow-x-auto rounded-md border bg-muted px-2.5 py-1.5 font-mono text-xs"><code
													>curl -X PUT -H "Authorization: Bearer &lt;key&gt;" "{apiOrigin}/api/archives/&lt;id&gt;/favorite"</code
												></pre>
										{/if}
										<ul class="list-disc pl-4 text-xs text-muted-foreground">
											<li>
												Interactive API docs:
												<a
													class="text-foreground underline"
													href={resolve('/docs')}
													target="_blank"
													rel="noreferrer">{apiOrigin}/docs</a
												>
											</li>
										</ul>
									</div>
								</div>
								<Dialog.Footer class="mt-4">
									<Button type="button" size="sm" onclick={closeCreateDialog}>Done</Button>
								</Dialog.Footer>
							{:else}
								<Dialog.Header>
									<Dialog.Title>Create API key</Dialog.Title>
									<Dialog.Description class="sr-only">
										Create a scoped key for external clients.
									</Dialog.Description>
								</Dialog.Header>
								<form
									class="flex flex-col gap-4"
									method="POST"
									action="?/createApiKey"
									use:enhance={({ cancel }) => {
										if (creatingKey) {
											cancel();

											return;
										}

										const submissionId = ++createRequestId;

										creatingKey = true;
										createError = null;

										return async ({ result }) => {
											try {
												if (result.type === 'success') {
													if (isCreatedKey(result.data)) {
														createdKey = result.data;
														createDialogOpen = true;
														copiedKey = null;
														copyError = false;
													}
													revokeError = null;
													revokeSuccess = null;
													if (createRequestId === submissionId) creatingKey = false;
													await preservingEdits(invalidateAll);
												} else if (result.type === 'failure') {
													createError =
														(result.data?.error as string | undefined) ??
														'Failed to create API key.';
												} else if (result.type === 'error') {
													createError = 'Failed to create API key.';
												}
											} finally {
												if (createRequestId === submissionId) creatingKey = false;
											}
										};
									}}
								>
									<Field.FieldGroup>
										<Field.Field>
											<Field.FieldLabel for="api-key-name">Name</Field.FieldLabel>
											<Input
												id="api-key-name"
												name="name"
												maxlength={64}
												required
												placeholder="Homepage dashboard"
												bind:value={apiKeyName}
											/>
										</Field.Field>
										<Field.FieldSet>
											<Field.FieldLegend>Scopes</Field.FieldLegend>
											<div class="flex flex-wrap gap-4" data-slot="checkbox-group">
												<label class="flex items-center gap-2 text-xs">
													<Checkbox name="scopes" value="read" bind:checked={apiKeyRead} />
													<span>Read</span>
												</label>
												<label class="flex items-center gap-2 text-xs">
													<Checkbox name="scopes" value="write" bind:checked={apiKeyWrite} />
													<span>Write</span>
												</label>
											</div>
											<Field.FieldDescription>
												Read allows GET and HEAD requests, write allows everything else.
											</Field.FieldDescription>
										</Field.FieldSet>
										<Field.Field>
											<Field.FieldLabel for="api-key-expiry">Expires</Field.FieldLabel>
											<Select.Root
												type="single"
												name="expiry"
												value={apiKeyExpiry}
												onValueChange={setApiKeyExpiry}
											>
												<Select.Trigger id="api-key-expiry" class="w-full">
													{apiKeyExpiryLabels[apiKeyExpiry]}
												</Select.Trigger>
												<Select.Content>
													<Select.Group>
														{#each apiKeyExpiryOptions as option (option.value)}
															<Select.Item value={option.value} label={option.label}>
																{option.label}
															</Select.Item>
														{/each}
													</Select.Group>
												</Select.Content>
											</Select.Root>
										</Field.Field>
									</Field.FieldGroup>
									{#if createError}
										<p class="text-sm text-destructive" role="alert">{createError}</p>
									{/if}
									<Dialog.Footer>
										<Button
											type="button"
											variant="outline"
											size="sm"
											disabled={creatingKey}
											onclick={closeCreateDialog}
										>
											Cancel
										</Button>
										<Button type="submit" size="sm" disabled={creatingKey}>
											{creatingKey ? 'Creating…' : 'Create API key'}
										</Button>
									</Dialog.Footer>
								</form>
							{/if}
						</Dialog.Content>
					</Dialog.Root>
				</div>

				<Card.Root class="mt-6">
					<Card.Header>
						<Card.Title>Your API keys</Card.Title>
					</Card.Header>
					<Card.Content>
						{#if revokeSuccess}
							<p
								id="api-key-revoke-status"
								role="status"
								tabindex="-1"
								class="mb-4 text-sm text-muted-foreground"
							>
								{revokeSuccess}
							</p>
						{/if}
						{#if revokeError}
							<p class="mb-4 text-sm text-destructive" role="alert">{revokeError}</p>
						{/if}
						{#if data.apiKeys.length === 0}
							<p class="text-sm text-muted-foreground">No API keys yet.</p>
						{:else}
							<div class="divide-y">
								{#each data.apiKeys as key (key.id)}
									{@const expired = isExpired(key.expires_at)}
									<div
										class="flex flex-wrap items-center justify-between gap-3 py-3 first:pt-0 last:pb-0"
									>
										<div class="min-w-0">
											<div class="flex flex-wrap items-center gap-2">
												<span class="font-medium">{key.name}</span>
												<code class="text-xs text-muted-foreground">{key.prefix}…</code>
												{#each key.scopes as scope (scope)}
													<Badge variant="secondary">{scope}</Badge>
												{/each}
												{#if expired}
													<Badge variant="destructive">Expired</Badge>
												{/if}
											</div>
											<p class="mt-1 text-xs text-muted-foreground">
												Created {formatDate(key.created_at)} · Expires
												{key.expires_at ? formatDate(key.expires_at) : 'never'}
											</p>
										</div>
										<Button
											type="button"
											variant="destructive"
											size="sm"
											disabled={revokingId !== null}
											aria-label={`Revoke ${key.name}`}
											onclick={() => openRevokeDialog(key)}
										>
											Revoke
										</Button>
									</div>
								{/each}
							</div>
						{/if}
					</Card.Content>
				</Card.Root>

				<AlertDialog.Root
					bind:open={revokeDialogOpen}
					onOpenChange={handleRevokeDialogOpenChange}
					onOpenChangeComplete={handleRevokeDialogOpenChangeComplete}
				>
					<AlertDialog.Content
						onEscapeKeydown={(e) => {
							if (revokingId !== null) e.preventDefault();
						}}
					>
						<AlertDialog.Header>
							<AlertDialog.Title>Revoke {revokeTarget?.name}?</AlertDialog.Title>
							<AlertDialog.Description>
								Clients using this key will stop working immediately. This cannot be undone.
							</AlertDialog.Description>
						</AlertDialog.Header>
						<form
							method="POST"
							action="?/revokeApiKey"
							use:enhance={({ cancel }) => {
								const target = revokeTarget;
								if (!target || revokingId !== null) {
									cancel();

									return;
								}

								revokingId = target.id;
								revokeError = null;
								revokeSuccess = null;

								return async ({ result, update }) => {
									try {
										if (result.type === 'success') {
											revokeError = null;
											revokeSuccess = `Revoked "${target.name}".`;
										} else if (result.type === 'failure') {
											revokeError =
												(result.data?.error as string | undefined) ?? 'Failed to revoke API key.';
										} else if (result.type === 'error') {
											revokeError = 'Failed to revoke API key.';
										}
										if (result.type !== 'error') {
											await updateKeepingEdits(update);
										}
									} finally {
										revokingId = null;
										revokeDialogOpen = false;
									}
								};
							}}
						>
							<input type="hidden" name="id" value={revokeTarget?.id ?? ''} />
							<AlertDialog.Footer>
								<Button
									type="button"
									variant="outline"
									size="sm"
									disabled={revokingId !== null}
									onclick={closeRevokeDialog}
								>
									Cancel
								</Button>
								<Button type="submit" variant="destructive" disabled={revokingId !== null}>
									{revokingId ? 'Revoking…' : 'Revoke'}
								</Button>
							</AlertDialog.Footer>
						</form>
					</AlertDialog.Content>
				</AlertDialog.Root>
			</Tabs.Content>

			<Tabs.Content value="security" class="settings-js-only">
				<SecuritySettings
					twoFactorEnabled={data.user.twoFactorEnabled === true}
					passkeys={data.passkeys}
				/>
			</Tabs.Content>
		</Tabs.Root>
	</div>

	<noscript>
		<style>
			.settings-app .settings-js-only {
				display: none !important;
			}
		</style>
		<div class="flex flex-col gap-6">
			<div>
				<h1 class="text-2xl font-bold tracking-tight">API keys</h1>
				<p class="mt-1 text-sm text-muted-foreground">
					JavaScript is disabled. Manage your API keys with the forms below.
				</p>
			</div>

			{#if createError}
				<p class="text-sm text-destructive" role="alert">{createError}</p>
			{/if}
			{#if revokeError}
				<p class="text-sm text-destructive" role="alert">{revokeError}</p>
			{/if}

			{#if createdKey}
				{@const key = createdKey}
				<Card.Root class="border-primary/50">
					<Card.Header>
						<Card.Title>API key created</Card.Title>
						<Card.Description>
							This is the only time the full key is shown. Copy it now and store it somewhere safe.
						</Card.Description>
					</Card.Header>
					<Card.Content>
						<code class="block overflow-x-auto rounded-md border bg-muted px-2.5 py-1.5 text-xs"
							>{key.key}</code
						>
						<p class="mt-2 text-xs text-muted-foreground">
							{key.name} · {key.scopes.join(', ')} · Expires
							{key.expires_at ? formatDate(key.expires_at) : 'never'}
						</p>
						<div class="mt-4 flex flex-col gap-2">
							<p class="text-xs text-muted-foreground">
								Send the key in the
								<code class="text-foreground">Authorization</code> header as a Bearer token:
							</p>
							{#if key.scopes.includes('read')}
								<pre
									class="overflow-x-auto rounded-md border bg-muted px-2.5 py-1.5 font-mono text-xs"><code
										>curl -H "Authorization: Bearer &lt;key&gt;" "{apiOrigin}/api/archives"</code
									></pre>
							{:else}
								<pre
									class="overflow-x-auto rounded-md border bg-muted px-2.5 py-1.5 font-mono text-xs"><code
										>curl -X PUT -H "Authorization: Bearer &lt;key&gt;" "{apiOrigin}/api/archives/&lt;id&gt;/favorite"</code
									></pre>
							{/if}
							<p class="text-xs text-muted-foreground">
								Interactive API docs:
								<a
									class="text-foreground underline"
									href={resolve('/docs')}
									target="_blank"
									rel="noreferrer">{apiOrigin}/docs</a
								>
							</p>
						</div>
					</Card.Content>
				</Card.Root>
			{/if}

			<Card.Root>
				<Card.Header>
					<Card.Title>Create API key</Card.Title>
					<Card.Description>
						Read allows GET and HEAD requests, write allows everything else.
					</Card.Description>
				</Card.Header>
				<Card.Content>
					<form class="flex flex-col gap-4" method="POST" action="?/createApiKey">
						<Field.FieldGroup>
							<Field.Field>
								<Field.FieldLabel for="fallback-api-key-name">Name</Field.FieldLabel>
								<Input
									id="fallback-api-key-name"
									name="name"
									maxlength={64}
									required
									placeholder="Homepage dashboard"
								/>
							</Field.Field>
							<Field.FieldSet>
								<Field.FieldLegend>Scopes</Field.FieldLegend>
								<div class="flex flex-wrap gap-4">
									<label class="flex items-center gap-2 text-xs">
										<input type="checkbox" name="scopes" value="read" checked />
										<span>Read</span>
									</label>
									<label class="flex items-center gap-2 text-xs">
										<input type="checkbox" name="scopes" value="write" />
										<span>Write</span>
									</label>
								</div>
							</Field.FieldSet>
							<Field.Field>
								<Field.FieldLabel for="fallback-api-key-expiry">Expires</Field.FieldLabel>
								<select
									id="fallback-api-key-expiry"
									name="expiry"
									class="h-8 w-full rounded-md border border-input bg-transparent px-2.5 py-1 text-xs"
								>
									{#each apiKeyExpiryOptions as option (option.value)}
										<option value={option.value} selected={option.value === 'never'}>
											{option.label}
										</option>
									{/each}
								</select>
							</Field.Field>
						</Field.FieldGroup>
						<div>
							<Button type="submit" size="sm">Create API key</Button>
						</div>
					</form>
				</Card.Content>
			</Card.Root>

			<Card.Root>
				<Card.Header>
					<Card.Title>Your API keys</Card.Title>
				</Card.Header>
				<Card.Content>
					{#if data.apiKeys.length === 0}
						<p class="text-sm text-muted-foreground">No API keys yet.</p>
					{:else}
						<div class="divide-y">
							{#each data.apiKeys as key (key.id)}
								{@const expired = isExpired(key.expires_at)}
								<div
									class="flex flex-wrap items-center justify-between gap-3 py-3 first:pt-0 last:pb-0"
								>
									<div class="min-w-0">
										<div class="flex flex-wrap items-center gap-2">
											<span class="font-medium">{key.name}</span>
											<code class="text-xs text-muted-foreground">{key.prefix}…</code>
											{#each key.scopes as scope (scope)}
												<Badge variant="secondary">{scope}</Badge>
											{/each}
											{#if expired}
												<Badge variant="destructive">Expired</Badge>
											{/if}
										</div>
										<p class="mt-1 text-xs text-muted-foreground">
											Created {formatDate(key.created_at)} · Expires
											{key.expires_at ? formatDate(key.expires_at) : 'never'}
										</p>
									</div>
									<details class="text-right">
										<summary
											aria-label={`Revoke ${key.name}`}
											class="inline-flex h-7 cursor-pointer list-none items-center rounded-md border border-transparent bg-destructive/10 px-2.5 text-xs font-medium text-destructive select-none hover:bg-destructive/20 [&::-webkit-details-marker]:hidden"
										>
											Revoke
										</summary>
										<form
											method="POST"
											action="?/revokeApiKey"
											class="mt-2 flex max-w-xs flex-col items-end gap-2"
										>
											<input type="hidden" name="id" value={key.id} />
											<p class="text-xs text-muted-foreground">
												Clients using this key will stop working immediately. This cannot be undone.
											</p>
											<Button
												type="submit"
												variant="destructive"
												size="sm"
												aria-label={`Confirm revoke ${key.name}`}
											>
												Confirm revoke
											</Button>
										</form>
									</details>
								</div>
							{/each}
						</div>
					{/if}
				</Card.Content>
			</Card.Root>
		</div>
	</noscript>
</div>
