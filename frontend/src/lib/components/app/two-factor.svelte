<script lang="ts">
	// Turns the User's Two-factor on (authenticator app, then Recovery codes) or off.
	import { encode } from 'uqr';
	import { toast } from 'svelte-sonner';
	import { api } from '#lib/api/client.js';
	import type { components } from '#lib/api/schema.js';
	import FormError from '#lib/components/app/form-error.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Card from '#lib/components/ui/card/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { Label } from '#lib/components/ui/label/index.js';
	import { t } from '#lib/i18n/index.svelte.js';
	import { request } from '#lib/ledger/request.js';
	import { session } from '#lib/session.svelte.js';

	let status = $state<components['schemas']['TwoFactor'] | null>(null);
	let secret = $state<components['schemas']['TwoFactorSecret'] | null>(null);
	let codes = $state<string[]>([]);
	let password = $state('');
	let code = $state('');
	let busy = $state(false);
	let error = $state('');

	const hasPassword = $derived(session.user?.hasPassword ?? true);
	const qr = $derived(secret ? encode(secret.uri, { border: 2 }) : null);
	// one square per dark module
	const qrPath = $derived(
		qr?.data
			.flatMap((row, y) => row.map((dark, x) => (dark ? `M${x} ${y}h1v1h-1z` : '')))
			.join('') ?? ''
	);

	async function load() {
		const res = await request(api.GET('/me/two-factor'));
		if (res.ok) status = res.data;
		else error = res.message;
	}
	void load();

	const current = () => (hasPassword ? { currentPassword: password } : {});

	async function run(
		e: SubmitEvent,
		action: () => Promise<{ ok: boolean; message?: string; code?: string }>
	) {
		e.preventDefault();
		busy = true;
		error = '';
		const res = await action();
		busy = false;
		code = '';
		if (!res.ok)
			error =
				res.code === 'invalid_credentials' ? t('security.password.wrong') : (res.message ?? '');
	}

	const start = (e: SubmitEvent) =>
		run(e, async () => {
			const res = await request(api.POST('/me/two-factor', { body: current() }));
			if (res.ok) {
				secret = res.data;
				password = '';
			}
			return res;
		});

	const confirm = (e: SubmitEvent) =>
		run(e, async () => {
			const res = await request(api.POST('/me/two-factor/confirm', { body: { code } }));
			if (res.ok) {
				secret = null;
				codes = res.data.codes;
			}
			return res;
		});

	const stop = (e: SubmitEvent) =>
		run(e, async () => {
			const res = await request(
				api.POST('/me/two-factor/disable', { body: { ...current(), code } })
			);
			if (res.ok) {
				password = '';
				toast.success(t('security.twoFactor.stopped'));
				await load();
			}
			return res;
		});

	function saved() {
		codes = [];
		// what this server kept closed until now was never loaded
		if (status?.required) location.reload();
		else void load();
	}
</script>

{#snippet passwordField()}
	{#if hasPassword}
		<input type="text" autocomplete="username" value={session.user?.login} hidden readonly />
		<div class="grid gap-2">
			<Label for="tf-password">{t('security.password.current')}</Label>
			<Input
				id="tf-password"
				type="password"
				autocomplete="current-password"
				required
				bind:value={password}
			/>
		</div>
	{/if}
{/snippet}

{#snippet codeField()}
	<div class="grid gap-2">
		<Label for="tf-code">{t('auth.field.code')}</Label>
		<Input
			id="tf-code"
			autocomplete="one-time-code"
			autocapitalize="none"
			spellcheck="false"
			maxlength={64}
			required
			bind:value={code}
		/>
	</div>
{/snippet}

<Card.Root>
	<Card.Header>
		<Card.Title>{t('security.twoFactor.title')}</Card.Title>
		<Card.Description>{t('security.twoFactor.description')}</Card.Description>
	</Card.Header>
	<Card.Content class="flex flex-col gap-4">
		<FormError message={error} />
		{#if codes.length}
			<p class="text-sm">{t('security.twoFactor.recovery')}</p>
			<ul class="grid grid-cols-1 gap-1 font-mono text-sm sm:grid-cols-2">
				{#each codes as c (c)}
					<li>{c}</li>
				{/each}
			</ul>
			<Button class="self-start" onclick={saved}>{t('security.twoFactor.saved')}</Button>
		{:else if secret && qr}
			<p class="text-sm">{t('security.twoFactor.scan')}</p>
			<!-- always dark on white: scanners need it -->
			<svg
				viewBox="0 0 {qr.size} {qr.size}"
				class="w-48 rounded-lg bg-white text-black"
				shape-rendering="crispEdges"
				role="img"
				aria-label={t('security.twoFactor.qr')}
			>
				<path d={qrPath} fill="currentColor" />
			</svg>
			<p class="text-sm">
				{t('security.twoFactor.key')}
				<code class="font-mono break-all select-all">{secret.secret}</code>
			</p>
			<form class="flex flex-col gap-4" onsubmit={confirm}>
				{@render codeField()}
				<Button type="submit" class="self-start" disabled={busy}>
					{t('security.twoFactor.confirm')}
				</Button>
			</form>
		{:else if status?.enabled}
			<p class="text-sm">{t('security.twoFactor.on', { count: status.recoveryCodesLeft })}</p>
			<form class="flex flex-col gap-4" onsubmit={stop}>
				{@render passwordField()}
				{@render codeField()}
				<Button type="submit" variant="outline" class="self-start" disabled={busy}>
					{t('security.twoFactor.stop')}
				</Button>
			</form>
		{:else if status}
			{#if status.required && hasPassword}
				<p class="text-sm font-medium">{t('security.twoFactor.required')}</p>
			{/if}
			<form class="flex flex-col gap-4" onsubmit={start}>
				{@render passwordField()}
				<Button type="submit" class="self-start" disabled={busy}>
					{t('security.twoFactor.start')}
				</Button>
			</form>
		{:else if !error}
			<p class="text-sm text-muted-foreground">{t('common.loading')}</p>
		{/if}
	</Card.Content>
</Card.Root>
