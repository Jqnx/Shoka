<script lang="ts">
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { authClient } from '$lib/auth/client';
	import * as Card from '$lib/components/ui/card/index.js';
	import { Button } from '$lib/components/ui/button/index.js';
	import { Input } from '$lib/components/ui/input/index.js';
	import { Label } from '$lib/components/ui/label/index.js';

	let mode = $state<'totp' | 'backup'>('totp');
	let code = $state('');
	let submitting = $state(false);
	let error = $state('');

	function switchMode() {
		mode = mode === 'totp' ? 'backup' : 'totp';
		code = '';
		error = '';
	}

	async function verify(event: SubmitEvent) {
		event.preventDefault();
		if (submitting) return;

		submitting = true;
		error = '';

		try {
			const result =
				mode === 'totp'
					? await authClient.twoFactor.verifyTotp({ code: code.trim() })
					: await authClient.twoFactor.verifyBackupCode({ code: code.trim() });

			if (result.error || !result.data) {
				error = result.error?.message || 'Verification failed.';
				return;
			}

			await goto(resolve('/'), { invalidateAll: true });
		} catch (e) {
			error = e instanceof Error ? e.message : 'Verification failed.';
		} finally {
			submitting = false;
		}
	}
</script>

<svelte:head>
	<title>Two-factor authentication | Shoka</title>
</svelte:head>

<div class="flex h-screen w-full items-center justify-center px-4">
	<Card.Root class="mx-auto w-full max-w-sm">
		<Card.Header>
			<Card.Title class="text-2xl">Two-factor authentication</Card.Title>
			<Card.Description>
				{mode === 'totp'
					? 'Enter the code from your authenticator app.'
					: 'Enter one of your backup codes.'}
			</Card.Description>
		</Card.Header>
		<Card.Content>
			<form class="grid gap-4" onsubmit={verify}>
				<div class="grid gap-2">
					<Label for="code">
						{mode === 'totp' ? 'Authentication code' : 'Backup code'}
					</Label>
					<Input
						id="code"
						bind:value={code}
						placeholder={mode === 'totp' ? '6-digit code' : 'XXXXX-XXXXX'}
						autocomplete={mode === 'totp' ? 'one-time-code' : 'off'}
						inputmode={mode === 'totp' ? 'numeric' : undefined}
					/>
				</div>
				{#if error}
					<p class="text-sm text-destructive" role="alert">{error}</p>
				{/if}
				<Button type="submit" class="w-full" disabled={submitting}>
					{submitting ? 'Verifying…' : 'Verify'}
				</Button>
			</form>
			<div class="mt-4 flex items-center justify-between gap-2 text-sm">
				<button type="button" class="underline" onclick={switchMode}>
					{mode === 'totp' ? 'Use a backup code instead' : 'Use an authentication code instead'}
				</button>
				<a href={resolve('/login')} class="underline">Back to login</a>
			</div>
		</Card.Content>
	</Card.Root>
</div>
