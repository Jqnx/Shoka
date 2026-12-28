<script lang="ts">
	import { onMount } from 'svelte';
	import { enhance } from '$app/forms';
	import { invalidateAll } from '$app/navigation';
	import { authClient } from '$lib/auth/client';
	import * as Card from '$lib/components/ui/card/index.js';
	import { Button } from '$lib/components/ui/button/index.js';
	import { Input } from '$lib/components/ui/input/index.js';
	import { Label } from '$lib/components/ui/label/index.js';
	import { Badge } from '$lib/components/ui/badge/index.js';
	import { Separator } from '$lib/components/ui/separator/index.js';
	import type { PasskeySummary } from '$lib/types';

	let {
		twoFactorEnabled,
		passkeys
	}: {
		twoFactorEnabled: boolean;
		passkeys: PasskeySummary[];
	} = $props();

	let enablePassword = $state('');
	let enabling = $state(false);
	let enableError = $state('');
	let totpSetup = $state<{ totpURI: string; backupCodes: string[] } | null>(null);
	let setupKey = $derived.by(() => {
		if (!totpSetup) return '';
		try {
			return new URL(totpSetup.totpURI).searchParams.get('secret') ?? '';
		} catch {
			return '';
		}
	});
	let verifyCode = $state('');
	let verifying = $state(false);
	let verifyError = $state('');

	let showRegenerate = $state(false);
	let regeneratePassword = $state('');
	let regenerating = $state(false);
	let regenerateError = $state('');
	let regeneratedCodes = $state<string[] | null>(null);

	let showDisable = $state(false);
	let disablePassword = $state('');
	let disabling = $state(false);
	let disableError = $state('');

	let passkeySupported = $state(false);
	let passkeyName = $state('');
	let addingPasskey = $state(false);
	let passkeyError = $state('');
	let deletingPasskeyId = $state<string | null>(null);

	onMount(() => {
		passkeySupported = window.isSecureContext && typeof PublicKeyCredential !== 'undefined';
	});

	async function startTotpEnable(event: SubmitEvent) {
		event.preventDefault();
		if (enabling) return;

		enabling = true;
		enableError = '';

		try {
			const { data, error } = await authClient.twoFactor.enable({ password: enablePassword });
			enablePassword = '';

			if (error || !data) {
				enableError = error?.message || 'Failed to start two-factor authentication.';
				return;
			}

			totpSetup = { totpURI: data.totpURI, backupCodes: data.backupCodes };
			verifyCode = '';
			verifyError = '';
		} catch (e) {
			enablePassword = '';
			enableError = e instanceof Error ? e.message : 'Failed to start two-factor authentication.';
		} finally {
			enabling = false;
		}
	}

	async function verifyTotpSetup(event: SubmitEvent) {
		event.preventDefault();
		if (verifying || !totpSetup) return;

		verifying = true;
		verifyError = '';

		try {
			const { data, error } = await authClient.twoFactor.verifyTotp({ code: verifyCode.trim() });
			if (error || !data) {
				verifyError = error?.message || 'Verification failed.';
				return;
			}

			totpSetup = null;
			verifyCode = '';
			await invalidateAll();
		} catch (e) {
			verifyError = e instanceof Error ? e.message : 'Verification failed.';
		} finally {
			verifying = false;
		}
	}

	function cancelTotpSetup() {
		totpSetup = null;
		verifyCode = '';
		verifyError = '';
	}

	function openRegenerate() {
		showDisable = false;
		disablePassword = '';
		disableError = '';
		showRegenerate = true;
		regeneratePassword = '';
		regenerateError = '';
	}

	function cancelRegenerate() {
		showRegenerate = false;
		regeneratePassword = '';
		regenerateError = '';
	}

	async function regenerateBackupCodes(event: SubmitEvent) {
		event.preventDefault();
		if (regenerating) return;

		regenerating = true;
		regenerateError = '';

		try {
			const { data, error } = await authClient.twoFactor.generateBackupCodes({
				password: regeneratePassword
			});
			regeneratePassword = '';

			if (error || !data) {
				regenerateError = error?.message || 'Failed to regenerate backup codes.';
				return;
			}

			regeneratedCodes = data.backupCodes;
			showRegenerate = false;
		} catch (e) {
			regeneratePassword = '';
			regenerateError = e instanceof Error ? e.message : 'Failed to regenerate backup codes.';
		} finally {
			regenerating = false;
		}
	}

	function openDisable() {
		showRegenerate = false;
		regeneratePassword = '';
		regenerateError = '';
		showDisable = true;
		disablePassword = '';
		disableError = '';
	}

	function cancelDisable() {
		showDisable = false;
		disablePassword = '';
		disableError = '';
	}

	async function disableTwoFactor(event: SubmitEvent) {
		event.preventDefault();
		if (disabling) return;

		disabling = true;
		disableError = '';

		try {
			const { data, error } = await authClient.twoFactor.disable({ password: disablePassword });
			disablePassword = '';

			if (error || !data) {
				disableError = error?.message || 'Failed to disable two-factor authentication.';
				return;
			}

			showDisable = false;
			regeneratedCodes = null;
			totpSetup = null;
			verifyCode = '';
			verifyError = '';
			await invalidateAll();
		} catch (e) {
			disablePassword = '';
			disableError =
				e instanceof Error ? e.message : 'Failed to disable two-factor authentication.';
		} finally {
			disabling = false;
		}
	}

	function passkeyErrorMessage(error: { code?: string; message?: string }): string {
		const code = error.code;
		if (code === 'ERROR_AUTHENTICATOR_PREVIOUSLY_REGISTERED') {
			return 'This authenticator is already registered.';
		}
		if (code === 'ERROR_CEREMONY_ABORTED' || code === 'AUTH_CANCELLED') {
			return 'Passkey setup was cancelled.';
		}
		if (
			code === 'FORBIDDEN' ||
			code === 'SESSION_NOT_FRESH' ||
			error.message?.toLowerCase().includes('session is not fresh')
		) {
			return 'Sign in again before adding a passkey.';
		}
		return error.message || 'Failed to add passkey.';
	}

	async function addPasskey() {
		if (addingPasskey) return;

		addingPasskey = true;
		passkeyError = '';

		try {
			const { data, error } = await authClient.passkey.addPasskey({
				name: passkeyName.trim() || undefined
			});

			if (error || !data) {
				passkeyError = error ? passkeyErrorMessage(error) : 'Failed to add passkey.';
				return;
			}

			passkeyName = '';
			await invalidateAll();
		} catch (e) {
			passkeyError = e instanceof Error ? e.message : 'Failed to add passkey.';
		} finally {
			addingPasskey = false;
		}
	}

	function formatDate(value: string) {
		return new Date(value).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' });
	}
</script>

<div class="flex flex-col gap-6">
	<Card.Root>
		<Card.Header>
			<Card.Title>Two-factor authentication</Card.Title>
			<Card.Description>
				Protect your account with an authenticator app and single-use backup codes.
			</Card.Description>
		</Card.Header>
		<Card.Content class="flex flex-col gap-4">
			{#if twoFactorEnabled}
				<div class="flex flex-wrap items-center gap-2">
					<Badge variant="secondary">Enabled</Badge>
					<p class="text-sm text-muted-foreground">
						Password sign-in requires a code from your authenticator app or a backup code.
					</p>
				</div>

				{#if regeneratedCodes}
					<div class="flex flex-col gap-2 rounded-md border p-3">
						<p class="text-sm font-medium">New backup codes</p>
						<p class="text-xs text-muted-foreground">
							Save these codes somewhere safe. They will not be shown again.
						</p>
						<div class="grid grid-cols-2 gap-1 font-mono text-sm">
							{#each regeneratedCodes as code (code)}
								<code>{code}</code>
							{/each}
						</div>
					</div>
				{/if}

				{#if showRegenerate}
					<form class="flex flex-col gap-3" onsubmit={regenerateBackupCodes}>
						<div class="grid gap-2">
							<Label for="regenerate-password">Password</Label>
							<Input
								id="regenerate-password"
								type="password"
								autocomplete="current-password"
								bind:value={regeneratePassword}
								required
							/>
						</div>
						{#if regenerateError}
							<p class="text-sm text-destructive" role="alert">{regenerateError}</p>
						{/if}
						<div class="flex flex-wrap gap-2">
							<Button type="submit" size="sm" disabled={regenerating}>
								{regenerating ? 'Regenerating…' : 'Confirm regenerate'}
							</Button>
							<Button
								type="button"
								variant="outline"
								size="sm"
								disabled={regenerating}
								onclick={cancelRegenerate}
							>
								Cancel
							</Button>
						</div>
					</form>
				{:else if showDisable}
					<form class="flex flex-col gap-3" onsubmit={disableTwoFactor}>
						<div class="grid gap-2">
							<Label for="disable-password">Password</Label>
							<Input
								id="disable-password"
								type="password"
								autocomplete="current-password"
								bind:value={disablePassword}
								required
							/>
						</div>
						{#if disableError}
							<p class="text-sm text-destructive" role="alert">{disableError}</p>
						{/if}
						<div class="flex flex-wrap gap-2">
							<Button type="submit" variant="destructive" size="sm" disabled={disabling}>
								{disabling ? 'Disabling…' : 'Confirm disable'}
							</Button>
							<Button
								type="button"
								variant="outline"
								size="sm"
								disabled={disabling}
								onclick={cancelDisable}
							>
								Cancel
							</Button>
						</div>
					</form>
				{:else}
					<div class="flex flex-wrap gap-2">
						<Button type="button" variant="outline" size="sm" onclick={openRegenerate}>
							Regenerate backup codes
						</Button>
						<Button type="button" variant="destructive" size="sm" onclick={openDisable}>
							Disable two-factor authentication
						</Button>
					</div>
				{/if}
			{:else if totpSetup}
				<div class="flex flex-col gap-3">
					<p class="text-sm font-medium">Set up your authenticator app</p>
					<p class="text-sm text-muted-foreground">
						Add this setup key to your authenticator app, or open the link on a device with one
						installed.
					</p>
					<div class="grid gap-2">
						<Label for="totp-setup-key">Setup key</Label>
						<Input
							id="totp-setup-key"
							readonly
							value={setupKey}
							class="font-mono text-xs"
							onfocus={(e) => e.currentTarget.select()}
							onclick={(e) => e.currentTarget.select()}
						/>
						<!-- eslint-disable-next-line svelte/no-navigation-without-resolve -- otpauth:// is an external authenticator-app URI -->
						<a href={totpSetup.totpURI} class="text-xs underline">Open in authenticator app</a>
					</div>
					<Separator />
					<div class="flex flex-col gap-2">
						<p class="text-sm font-medium">Backup codes</p>
						<p class="text-xs text-muted-foreground">
							Save these codes somewhere safe. They will not be shown again.
						</p>
						<div class="grid grid-cols-2 gap-1 font-mono text-sm">
							{#each totpSetup.backupCodes as code (code)}
								<code>{code}</code>
							{/each}
						</div>
					</div>
				</div>

				<form class="flex flex-col gap-3" onsubmit={verifyTotpSetup}>
					<div class="grid gap-2">
						<Label for="setup-verification-code">Authentication code</Label>
						<Input
							id="setup-verification-code"
							bind:value={verifyCode}
							placeholder="6-digit code"
							autocomplete="one-time-code"
							inputmode="numeric"
							required
						/>
					</div>
					{#if verifyError}
						<p class="text-sm text-destructive" role="alert">{verifyError}</p>
					{/if}
					<div class="flex flex-wrap gap-2">
						<Button type="submit" size="sm" disabled={verifying}>
							{verifying ? 'Verifying…' : 'Verify and enable'}
						</Button>
						<Button
							type="button"
							variant="outline"
							size="sm"
							disabled={verifying}
							onclick={cancelTotpSetup}
						>
							Cancel
						</Button>
					</div>
				</form>
			{:else}
				<div class="flex flex-wrap items-center gap-2">
					<Badge variant="outline">Not enabled</Badge>
					<p class="text-sm text-muted-foreground">
						Use an authenticator app to generate sign-in codes.
					</p>
				</div>

				<form class="flex flex-col gap-3" onsubmit={startTotpEnable}>
					<div class="grid gap-2">
						<Label for="enable-password">Password</Label>
						<Input
							id="enable-password"
							type="password"
							autocomplete="current-password"
							bind:value={enablePassword}
							required
						/>
					</div>
					{#if enableError}
						<p class="text-sm text-destructive" role="alert">{enableError}</p>
					{/if}
					<Button type="submit" size="sm" disabled={enabling}>
						{enabling ? 'Checking…' : 'Continue'}
					</Button>
				</form>
			{/if}
		</Card.Content>
	</Card.Root>

	<Card.Root>
		<Card.Header>
			<Card.Title>Passkeys</Card.Title>
			<Card.Description>
				Sign in without a password using a passkey saved on a device.
			</Card.Description>
		</Card.Header>
		<Card.Content class="flex flex-col gap-4">
			<div class="flex flex-col gap-2">
				<Label for="passkey-name">Passkey name (optional)</Label>
				<div class="flex flex-wrap gap-2">
					<Input
						id="passkey-name"
						bind:value={passkeyName}
						placeholder="Laptop"
						class="min-w-0 flex-1"
					/>
					<Button
						type="button"
						size="sm"
						disabled={!passkeySupported || addingPasskey}
						onclick={addPasskey}
					>
						{addingPasskey ? 'Adding…' : 'Add passkey'}
					</Button>
				</div>
				{#if !passkeySupported}
					<p class="text-xs text-muted-foreground">
						Passkeys require HTTPS or localhost and a supported browser.
					</p>
				{/if}
				{#if passkeyError}
					<p class="text-sm text-destructive" role="alert">{passkeyError}</p>
				{/if}
			</div>

			<Separator />

			{#if passkeys.length === 0}
				<p class="text-sm text-muted-foreground">No passkeys yet.</p>
			{:else}
				<div class="divide-y">
					{#each passkeys as passkey (passkey.id)}
						<div
							class="flex flex-wrap items-center justify-between gap-3 py-3 first:pt-0 last:pb-0"
						>
							<div class="min-w-0">
								<p class="font-medium">{passkey.name || 'Unnamed passkey'}</p>
								{#if passkey.created_at}
									<p class="mt-1 text-xs text-muted-foreground">
										Created {formatDate(passkey.created_at)}
									</p>
								{/if}
							</div>
							<form
								method="POST"
								action="?/deletePasskey"
								use:enhance={({ cancel }) => {
									if (deletingPasskeyId !== null) {
										cancel();

										return;
									}

									deletingPasskeyId = passkey.id;
									passkeyError = '';

									return async ({ result, update }) => {
										try {
											if (result.type === 'success') {
												passkeyError = '';
												await update();
											} else if (result.type === 'failure') {
												passkeyError =
													(result.data?.error as string | undefined) ?? 'Failed to remove passkey.';
											} else {
												passkeyError = 'Failed to remove passkey.';
											}
										} finally {
											deletingPasskeyId = null;
										}
									};
								}}
							>
								<input type="hidden" name="id" value={passkey.id} />
								<Button
									type="submit"
									variant="destructive"
									size="sm"
									disabled={deletingPasskeyId !== null}
								>
									{deletingPasskeyId === passkey.id ? 'Removing…' : 'Remove'}
								</Button>
							</form>
						</div>
					{/each}
				</div>
			{/if}
		</Card.Content>
	</Card.Root>
</div>
