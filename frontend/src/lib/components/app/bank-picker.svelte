<script lang="ts">
	import { api } from '#lib/api/client.js';
	import FormError from '#lib/components/app/form-error.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Card from '#lib/components/ui/card/index.js';
	import { Label } from '#lib/components/ui/label/index.js';
	import type { Bank, ConnectorInfo } from '#lib/connections/mapping.js';
	import { i18n, t } from '#lib/i18n/index.svelte.js';
	import { SELECT_CLASS } from '#lib/ledger/data.js';
	import { request } from '#lib/ledger/request.js';

	/** What to link a bank with, and which bank when the Connector has no window of its own to pick it. */
	let {
		connectors,
		busy = false,
		onpick,
		oncancel
	}: {
		connectors: ConnectorInfo[];
		busy?: boolean;
		/** Without a bank for a Connector whose window picks it. */
		onpick: (connector: string, bankId?: string) => void;
		oncancel: () => void;
	} = $props();

	let picked = $state('');
	const connector = $derived(connectors.find((c) => c.id === picked) ?? connectors[0]);
	const redirect = $derived(connector?.flow === 'redirect');

	const names = $derived(new Intl.DisplayNames([i18n.locale], { type: 'region' }));
	const countries = $derived(
		(connector?.countries ?? [])
			.map((code) => ({ code, name: names.of(code) ?? code }))
			.sort((a, b) => a.name.localeCompare(b.name, i18n.locale))
	);
	let chosen = $state('');
	// the one asked for, else that of the browser's language, else the first
	const country = $derived(
		[chosen, new Intl.Locale(navigator.language).region].find((c) =>
			countries.some((x) => x.code === c)
		) ??
			countries[0]?.code ??
			''
	);

	let banks = $state.raw<Bank[] | null>(null);
	let bankId = $state('');
	let error = $state('');

	$effect(() => {
		banks = null;
		bankId = '';
		error = '';
		if (!redirect || !country) return;
		let stale = false;
		void request(
			api.GET('/connectors/{connectorId}/banks', {
				params: { path: { connectorId: connector.id }, query: { country } }
			})
		).then((res) => {
			if (stale) return;
			if (res.ok) banks = res.data.toSorted((a, b) => a.name.localeCompare(b.name, i18n.locale));
			else error = res.message;
		});
		return () => (stale = true);
	});

	function submit(e: SubmitEvent) {
		e.preventDefault();
		if (redirect) onpick(connector.id, bankId);
		else onpick(connector.id);
	}
</script>

<Card.Root class="mb-6">
	<Card.Header>
		<Card.Title>{t('bank.pick.title')}</Card.Title>
		{#if redirect}
			<Card.Description>{t('bank.pick.hint')}</Card.Description>
		{/if}
	</Card.Header>
	<Card.Content>
		<form class="flex flex-col gap-4" onsubmit={submit}>
			{#if connectors.length > 1}
				<div class="space-y-2">
					<Label for="bank-connector">{t('bank.pick.service')}</Label>
					<select
						id="bank-connector"
						class={SELECT_CLASS}
						bind:value={() => connector.id, (id) => (picked = id)}
					>
						{#each connectors as c (c.id)}
							<option value={c.id}>{c.name}</option>
						{/each}
					</select>
				</div>
			{/if}
			{#if redirect}
				{#if countries.length > 1}
					<div class="space-y-2">
						<Label for="bank-country">{t('bank.pick.country')}</Label>
						<select
							id="bank-country"
							class={SELECT_CLASS}
							bind:value={() => country, (code) => (chosen = code)}
						>
							{#each countries as c (c.code)}
								<option value={c.code}>{c.name}</option>
							{/each}
						</select>
					</div>
				{/if}
				<FormError message={error} />
				{#if banks?.length === 0}
					<p class="text-sm text-muted-foreground">{t('bank.pick.none')}</p>
				{:else if !error}
					<div class="space-y-2">
						<Label for="bank-bank">{t('bank.pick.bank')}</Label>
						<select
							id="bank-bank"
							class={SELECT_CLASS}
							bind:value={bankId}
							required
							disabled={banks === null}
						>
							<option value="" disabled>
								{banks === null ? t('common.loading') : t('bank.map.choose')}
							</option>
							{#each banks ?? [] as b (b.id)}
								<option value={b.id}>{b.name}</option>
							{/each}
						</select>
					</div>
				{/if}
			{/if}
			<div class="flex gap-2">
				<Button type="submit" disabled={busy || (redirect && !bankId)}>
					{t('bank.pick.continue')}
				</Button>
				<Button type="button" variant="ghost" onclick={oncancel}>{t('common.cancel')}</Button>
			</div>
		</form>
	</Card.Content>
</Card.Root>
