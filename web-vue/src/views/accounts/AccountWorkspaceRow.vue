<template>
  <tr class="border-t border-border transition-colors" :class="rowClass(item)">
    <td class="py-3 pr-4 align-middle">
      <Checkbox :model-value="false" disabled />
    </td>
    <td class="py-3 pr-5 pl-8 align-middle">
      <span class="inline-flex items-center rounded border border-border bg-muted/30 px-2 py-0.5 text-xs text-muted-foreground">
        工作区
      </span>
    </td>
    <td class="py-3 pr-5 align-middle">
      <p class="font-medium text-foreground">{{ accountSourceText(item) }}</p>
    </td>
    <td class="py-3 pr-5 align-middle">
      <StatusDetailPill
        :label="statusText(item)"
        :tone-class="`${statusClass(item)} border-border`"
        title="状态详情"
        detail-label="状态说明"
        raw-error-label="原始报错"
        :card-class="statusDetailCardClass"
        :detail="statusDetailText(item)"
        :raw-error="statusRawError(item)"
      />
    </td>
    <td class="py-3 pr-5 align-middle">
      <p class="max-w-[16rem] truncate text-sm font-medium text-foreground">{{ workspaceDisplayName(parent, item) }}</p>
      <p class="mt-1 max-w-[16rem] truncate font-mono text-xs text-muted-foreground">{{ item.account_id || item.id }}</p>
    </td>
    <td class="py-3 pr-5 align-middle text-xs text-muted-foreground">
      {{ accountCreatedText(item) }}
    </td>
    <td class="py-3 pr-5 align-middle font-mono text-sm tabular-nums text-foreground">
      {{ accountQuotaText(item) }}
    </td>
    <td class="py-3 pr-5 align-middle text-xs text-muted-foreground">
      {{ accountRestoreText(item) }}
    </td>
    <td class="py-3 pr-5 align-middle text-xs text-muted-foreground">-</td>
    <td class="py-3 text-right align-middle">
      <Button size="xs" variant="outline" root-class="w-14 justify-center" @click="emit('toggle-enabled', item)">
        {{ item.enabled ? '停用' : '启用' }}
      </Button>
    </td>
  </tr>
</template>

<script setup lang="ts">
import { Button, Checkbox, StatusDetailPill } from 'nanocat-ui'

import type { Account } from '@/api/accounts'
import {
  accountCreatedText,
  accountQuotaText,
  accountRestoreText,
  accountSourceText,
  rowClass,
  statusClass,
  statusRawError,
  statusText,
} from './viewUtils'
import { workspaceDisplayName } from './workspaceDisplay'

withDefaults(defineProps<{
  item: Account
  parent: Account
  statusDetailCardClass?: string
  statusDetailText: (item: Account) => string
}>(), {
  statusDetailCardClass: '',
})

const emit = defineEmits<{
  (e: 'toggle-enabled', item: Account): void
}>()
</script>
