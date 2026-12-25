<script lang="ts">
	import * as Tabs from '$lib/components/ui/tabs/index.js';
	import * as Card from '$lib/components/ui/card/index.js';
	import * as Form from '$lib/components/ui/form/index.js';
	import { Input } from '$lib/components/ui/input/index.js';
	import { Button } from '$lib/components/ui/button/index.js';
	import { Badge } from '$lib/components/ui/badge/index.js';
	import { Checkbox } from '$lib/components/ui/checkbox/index.js';
	import { Label } from '$lib/components/ui/label/index.js';
	import { Plus } from '@lucide/svelte';
	import { enhance } from '$app/forms';
	import { superForm } from 'sveltekit-superforms';
	import { zod4Client } from 'sveltekit-superforms/adapters';
	import { profileSchema } from '$lib/schemas/profile';
	import { changePasswordSchema } from '$lib/schemas/change-password';
	import { invalidateAll } from '$app/navigation';
	import ThemePreviewCard from '$lib/components/theme/ThemePreviewCard.svelte';
	import ThemeEditorDialog from '$lib/components/theme/ThemeEditorDialog.svelte';
	import AvatarCard from '$lib/components/settings/AvatarCard.svelte';
	import { theme as themeController } from '$lib/themes/theme.svelte';
	import { DEFAULT_THEME_ID } from '$lib/themes/presets';
	import type { Theme } from '$lib/themes/types';
	import type { CreatedApiKey } from '$lib/types';

	let { data, form } = $props();

	// A no-JavaScript action POST re-renders the page, so open the tab that
	// contains the action result instead of leaving it hidden on Account.
	// svelte-ignore state_referenced_locally
	let tab = $state(
		form && (form.action === 'createApiKey' || form.action === 'revokeApiKey')
			? 'api-keys'
			: 'account'
	);

	// --- API keys ---
	let copiedKey = $state<string | null>(null);
	let creatingKey = $state(false);
	let revokingId = $state<string | null>(null);
	let apiKeyName = $state('');
	let apiKeyRead = $state(true);
	let apiKeyWrite = $state(false);
	let apiKeyExpires = $state('');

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

	function isRevokedKey(value: unknown): value is { action: 'revokeApiKey'; revokedId: string } {
		return (
			typeof value === 'object' &&
			value !== null &&
			'action' in value &&
			value.action === 'revokeApiKey' &&
			'revokedId' in value &&
			typeof value.revokedId === 'string'
		);
	}

	// Seed from the action result for the non-JavaScript POST path; the enhance
	// callback below keeps it across unrelated form actions until navigation.
	// svelte-ignore state_referenced_locally
	let createdKey = $state<CreatedApiKey | null>(isCreatedKey(form) ? form : null);
	const createError = $derived(
		form && form.action === 'createApiKey' && 'error' in form ? form.error : null
	);
	const revokeError = $derived(
		form && form.action === 'revokeApiKey' && 'error' in form ? form.error : null
	);

	async function copyKey(key: string) {
		try {
			await navigator.clipboard.writeText(key);
			copiedKey = key;
		} catch {
			copiedKey = null;
		}
	}

	function formatDate(value: string) {
		return new Date(value).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' });
	}

	function formatExpiryDate(value: string) {
		return new Date(value).toLocaleDateString(undefined, {
			dateStyle: 'medium',
			timeZone: 'UTC'
		});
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

	// API key actions invalidate the page, so the load re-seeds both superforms
	// and would discard whatever was typed in the Account tab. Snapshot and
	// restore them across those updates, matching the admin users page.
	async function updateKeepingEdits(
		update: (options?: { reset?: boolean; invalidateAll?: boolean }) => Promise<void>,
		options?: { reset?: boolean }
	) {
		const profileEdit = { ...$profileData };
		const passwordEdit = { ...$passwordData };

		await update(options);

		$profileData = profileEdit;
		$passwordData = passwordEdit;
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
	<Tabs.Root bind:value={tab} class="gap-6">
		<Tabs.List class="self-center">
			<Tabs.Trigger value="account">Account</Tabs.Trigger>
			<Tabs.Trigger value="appearance">Appearance</Tabs.Trigger>
			<Tabs.Trigger value="api-keys">API keys</Tabs.Trigger>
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
									<Input {...props} bind:value={$profileData.name} />
								{/snippet}
							</Form.Control>
							<Form.FieldErrors />
						</Form.Field>
						<Form.Field form={profile} name="username">
							<Form.Control>
								{#snippet children({ props })}
									<Form.Label>Username</Form.Label>
									<Input {...props} bind:value={$profileData.username} />
								{/snippet}
							</Form.Control>
							<Form.FieldErrors />
						</Form.Field>
					</Card.Content>
					<Card.Footer class="gap-3">
						<Button type="submit" size="sm" disabled={$profileSubmitting}>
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
									<Input {...props} type="password" bind:value={$passwordData.currentPassword} />
								{/snippet}
							</Form.Control>
							<Form.FieldErrors />
						</Form.Field>
						<Form.Field form={password} name="newPassword">
							<Form.Control>
								{#snippet children({ props })}
									<Form.Label>New password</Form.Label>
									<Input {...props} type="password" bind:value={$passwordData.newPassword} />
								{/snippet}
							</Form.Control>
							<Form.FieldErrors />
						</Form.Field>
						<Form.Field form={password} name="confirmPassword">
							<Form.Control>
								{#snippet children({ props })}
									<Form.Label>Confirm new password</Form.Label>
									<Input {...props} type="password" bind:value={$passwordData.confirmPassword} />
								{/snippet}
							</Form.Control>
							<Form.FieldErrors />
						</Form.Field>
					</Card.Content>
					<Card.Footer class="gap-3">
						<Button type="submit" size="sm" disabled={$passwordSubmitting}>
							{$passwordSubmitting ? 'Saving…' : 'Change password'}
						</Button>
						{#if passwordSaved}
							<p class="text-sm text-muted-foreground">Password changed.</p>
						{/if}
					</Card.Footer>
				</form>
			</Card.Root>
		</Tabs.Content>

		<Tabs.Content value="appearance">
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
					<ThemePreviewCard theme={t} active={t.id === activeId} onselect={() => selectTheme(t)} />
				{/each}
			</div>

			{#key editorNonce}
				<ThemeEditorDialog bind:open={editorOpen} seed={editorSeed} editingId={editorEditingId} />
			{/key}
		</Tabs.Content>

		<Tabs.Content value="api-keys">
			<h1 class="text-2xl font-bold tracking-tight">API keys</h1>
			<p class="mt-1 text-sm text-muted-foreground">
				Create scoped tokens for external clients. Send one as
				<code class="text-foreground">Authorization: Bearer &lt;key&gt;</code>.
			</p>

			<Card.Root class="mt-6">
				<form
					class="contents"
					method="POST"
					action="?/createApiKey"
					use:enhance={({ cancel }) => {
						if (creatingKey) {
							cancel();

							return;
						}

						creatingKey = true;

						return async ({ result, update }) => {
							try {
								await updateKeepingEdits(update, { reset: false });

								if (result.type === 'success') {
									if (isCreatedKey(result.data)) {
										createdKey = result.data;
									}

									apiKeyName = '';
									apiKeyRead = true;
									apiKeyWrite = false;
									apiKeyExpires = '';
								}
							} finally {
								creatingKey = false;
							}
						};
					}}
				>
					<Card.Header>
						<Card.Title>Create API key</Card.Title>
						<Card.Description>
							Read allows GET and HEAD requests; write allows everything else.
						</Card.Description>
					</Card.Header>
					<Card.Content>
						<div class="grid gap-4">
							<div class="grid gap-2">
								<Label for="api-key-name">Name</Label>
								<Input
									id="api-key-name"
									name="name"
									maxlength={64}
									required
									placeholder="Homepage dashboard"
									bind:value={apiKeyName}
								/>
							</div>
							<div class="grid gap-2">
								<Label>Scopes</Label>
								<div class="flex flex-wrap gap-4">
									<label class="flex items-center gap-2 text-sm">
										<Checkbox name="scopes" value="read" bind:checked={apiKeyRead} />
										<span>Read</span>
									</label>
									<label class="flex items-center gap-2 text-sm">
										<Checkbox name="scopes" value="write" bind:checked={apiKeyWrite} />
										<span>Write</span>
									</label>
								</div>
							</div>
							<div class="grid gap-2">
								<Label for="api-key-expires">Expires (optional)</Label>
								<Input
									id="api-key-expires"
									name="expires_at"
									type="date"
									class="w-fit"
									bind:value={apiKeyExpires}
								/>
								<p class="text-xs text-muted-foreground">
									Leave empty for a key that does not expire.
								</p>
							</div>
						</div>
						{#if createError}
							<p class="mt-4 text-sm text-destructive" role="alert">{createError}</p>
						{/if}
					</Card.Content>
					<Card.Footer>
						<Button type="submit" size="sm" disabled={creatingKey}>Create API key</Button>
					</Card.Footer>
				</form>
			</Card.Root>

			{#if createdKey}
				{@const key = createdKey}
				<Card.Root class="mt-6 border-primary/50">
					<Card.Header>
						<Card.Title>Copy your new API key</Card.Title>
						<Card.Description>
							This is the only time the full key is shown. Store it somewhere safe.
						</Card.Description>
					</Card.Header>
					<Card.Content>
						<div class="flex flex-wrap items-center gap-2">
							<code
								class="min-w-0 flex-1 overflow-x-auto rounded-md border bg-muted px-2.5 py-1.5 text-xs"
								>{key.key}</code
							>
							<Button type="button" variant="outline" size="sm" onclick={() => copyKey(key.key)}>
								{copiedKey === key.key ? 'Copied' : 'Copy'}
							</Button>
						</div>
						<p class="mt-2 text-sm text-muted-foreground">
							{key.name} · {key.scopes.join(', ')}
						</p>
					</Card.Content>
				</Card.Root>
			{/if}

			<Card.Root class="mt-6">
				<Card.Header>
					<Card.Title>Your API keys</Card.Title>
					<Card.Description>Revoking a key takes effect immediately.</Card.Description>
				</Card.Header>
				<Card.Content>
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
											{key.expires_at ? formatExpiryDate(key.expires_at) : 'never'}
										</p>
									</div>
									<form
										method="POST"
										action="?/revokeApiKey"
										use:enhance={({ cancel }) => {
											if (revokingId !== null) {
												cancel();

												return;
											}

											if (
												!confirm(
													`Revoke "${key.name}"? Clients using this key will stop working immediately.`
												)
											) {
												cancel();

												return;
											}

											revokingId = key.id;

											return async ({ result, update }) => {
												try {
													await updateKeepingEdits(update);

													if (
														result.type === 'success' &&
														isRevokedKey(result.data) &&
														result.data.revokedId === createdKey?.id
													) {
														createdKey = null;
														copiedKey = null;
													}
												} finally {
													revokingId = null;
												}
											};
										}}
									>
										<input type="hidden" name="id" value={key.id} />
										<Button
											type="submit"
											variant="destructive"
											size="sm"
											disabled={revokingId !== null}
											aria-label={`Revoke ${key.name}`}
										>
											Revoke
										</Button>
									</form>
								</div>
							{/each}
						</div>
					{/if}
				</Card.Content>
			</Card.Root>
		</Tabs.Content>
	</Tabs.Root>
</div>
