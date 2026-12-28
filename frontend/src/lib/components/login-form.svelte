<script lang="ts">
	import { onMount } from 'svelte';
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { authClient } from '$lib/auth/client';
	import * as Card from '$lib/components/ui/card/index.js';
	import { Button } from '$lib/components/ui/button/index.js';
	import { Input } from '$lib/components/ui/input/index.js';
	import * as Form from '$lib/components/ui/form/index.js';
	import { type SuperValidated, type Infer, superForm } from 'sveltekit-superforms';
	import { loginSchema, type LoginSchema } from '$lib/schemas/login';
	import { zod4Client } from 'sveltekit-superforms/adapters';
	import Label from './ui/label/label.svelte';

	let {
		data
	}: {
		data: { form: SuperValidated<Infer<LoginSchema>>; signupEnabled: boolean };
	} = $props();

	// svelte-ignore state_referenced_locally
	const form = superForm(data.form, {
		validators: zod4Client(loginSchema)
	});

	const { form: formData, enhance } = form;

	let passkeySupported = $state(false);
	let passkeyBusy = $state(false);
	let passkeyError = $state('');

	onMount(() => {
		passkeySupported = window.isSecureContext && typeof PublicKeyCredential !== 'undefined';
	});

	async function signInWithPasskey() {
		if (passkeyBusy) return;
		passkeyBusy = true;
		passkeyError = '';

		try {
			const { error } = await authClient.signIn.passkey();
			if (error) {
				passkeyError =
					'code' in error && error.code === 'AUTH_CANCELLED'
						? 'Passkey sign-in was cancelled or failed.'
						: error.message || 'Passkey sign-in failed.';
				return;
			}
			await goto(resolve('/'), { invalidateAll: true });
		} catch (e) {
			passkeyError = e instanceof Error ? e.message : 'Passkey sign-in failed.';
		} finally {
			passkeyBusy = false;
		}
	}
</script>

<Card.Root class="mx-auto w-full max-w-sm">
	<Card.Header>
		<Card.Title class="text-2xl">Login</Card.Title>
	</Card.Header>
	<Card.Content>
		<form method="POST" use:enhance>
			<Form.Field {form} name="username">
				<Form.Control>
					{#snippet children({ props })}
						<Form.Label>Username</Form.Label>
						<Input {...props} bind:value={$formData.username} />
					{/snippet}
				</Form.Control>
				<Form.FieldErrors />
			</Form.Field>
			<Form.Field {form} name="password">
				<Form.Control>
					{#snippet children({ props })}
						<Form.Label>Password</Form.Label>
						<Input {...props} bind:value={$formData.password} type="password" />
					{/snippet}
				</Form.Control>
				<Form.FieldErrors />
			</Form.Field>
			<Form.Field {form} name="rememberMe">
				<Form.Control>
					{#snippet children({ props })}
						<label class="flex items-center gap-2 text-sm font-normal">
							<input
								{...props}
								type="checkbox"
								bind:checked={$formData.rememberMe}
								class="size-4 shrink-0 accent-primary"
							/>
							Remember me
						</label>
					{/snippet}
				</Form.Control>
				<Form.FieldErrors />
			</Form.Field>
			<Form.Button class="w-full">Login</Form.Button>
			{#if data.signupEnabled}
				<Label
					class="justify-self-center pt-2 text-left text-sm leading-normal font-normal text-muted-foreground"
				>
					Don't have an account? <a href={resolve('/signup')} class="underline">Sign up</a>
				</Label>
			{/if}
		</form>
		<div class="mt-4 grid gap-2">
			<div class="flex items-center gap-2 text-xs text-muted-foreground">
				<span class="h-px flex-1 bg-border"></span>
				or
				<span class="h-px flex-1 bg-border"></span>
			</div>
			<Button
				type="button"
				variant="outline"
				class="w-full"
				disabled={!passkeySupported || passkeyBusy}
				onclick={signInWithPasskey}
			>
				{passkeyBusy ? 'Waiting for passkey…' : 'Sign in with a passkey'}
			</Button>
			{#if !passkeySupported}
				<p class="text-xs text-muted-foreground">
					Passkeys require HTTPS or localhost and a supported browser.
				</p>
			{/if}
			{#if passkeyError}
				<p class="text-sm text-destructive" role="alert">{passkeyError}</p>
			{/if}
		</div>
	</Card.Content>
</Card.Root>
