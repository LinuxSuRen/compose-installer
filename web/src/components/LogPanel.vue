<template>
  <div class="card">
    <div :class="['status', status]" role="status" aria-live="polite">
      {{ statusText }}
      <span class="muted" style="margin-left:10px">⏱ {{ elapsedText }}</span>
      <span v-if="jobId" class="muted">({{ jobId }})</span>
    </div>
    <div ref="box" class="log-box" role="log" aria-label="job log">{{ lines.join('\n') }}</div>
  </div>
</template>

<script setup>
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { api } from '../api'

const props = defineProps({ jobId: { type: String, required: true } })
const emit = defineEmits(['status'])

const lines = ref([])
const status = ref('running')
const errText = ref('')
const box = ref(null)
const startedAtMs = ref(0)
const durationMs = ref(0)
const nowMs = ref(Date.now())

const statusText = ref('Running…')

// Elapsed time ticks locally every second while running; once finished, the
// server-reported total duration wins.
const elapsedText = computed(() => {
  if (status.value !== 'running' && durationMs.value) {
    return fmt(durationMs.value)
  }
  if (!startedAtMs.value) return '—'
  return fmt(Math.max(0, nowMs.value - startedAtMs.value))
})

let offset = 0
let pollTimer = null
let tickTimer = null
let pollSeq = 0
let failures = 0

watch(() => props.jobId, reset, { immediate: true })

function reset () {
  pollSeq++
  lines.value = []
  status.value = 'running'
  statusText.value = 'Running…'
  errText.value = ''
  startedAtMs.value = 0
  durationMs.value = 0
  offset = 0
  failures = 0
  clearInterval(pollTimer)
  clearInterval(tickTimer)
  pollTimer = setInterval(poll, 1000)
  tickTimer = setInterval(() => { nowMs.value = Date.now() }, 1000)
  poll()
}

async function poll () {
  if (!props.jobId) return
  const seq = pollSeq
  const jobId = props.jobId
  try {
    const data = await api.job(jobId, offset)
    // A stale response from a previous job (or a reset while in flight) must
    // not append logs or overwrite the current status.
    if (seq !== pollSeq || jobId !== props.jobId) return
    failures = 0
    if (data.lines?.length) {
      lines.value.push(...data.lines)
      offset = data.total
      nextTick(() => { if (box.value) box.value.scrollTop = box.value.scrollHeight })
    }
    status.value = data.status
    emit('status', data.status)
    errText.value = data.err || ''
    if (data.startedAtMs) startedAtMs.value = data.startedAtMs
    if (data.durationMs) durationMs.value = data.durationMs
    if (data.status === 'success') statusText.value = '✔ Success'
    else if (data.status === 'failed') statusText.value = '✖ Failed: ' + (errText.value || 'see log')
    else statusText.value = 'Running…'
    if (data.status !== 'running') {
      clearInterval(pollTimer)
      clearInterval(tickTimer)
      pollTimer = null
      tickTimer = null
    }
  } catch (e) {
    if (seq !== pollSeq || jobId !== props.jobId) return
    const msg = e && e.message ? e.message : String(e)
    // The server drops jobs when it restarts: stop polling and say so instead
    // of retrying forever behind a frozen "Running…".
    if (/(->\s*404|not found)/i.test(msg)) {
      clearInterval(pollTimer)
      clearInterval(tickTimer)
      pollTimer = null
      tickTimer = null
      status.value = 'failed'
      statusText.value = '✖ Job no longer exists on the server (it may have restarted); logs are lost'
      emit('status', 'failed')
      return
    }
    failures++
    if (failures >= 3) {
      statusText.value = 'Reconnecting… (' + msg + ')'
    }
  }
}

function fmt (ms) {
  const total = Math.floor(ms / 1000)
  const h = Math.floor(total / 3600)
  const m = Math.floor((total % 3600) / 60)
  const s = total % 60
  if (h > 0) return `${h}:${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}`
  return `${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}`
}

onBeforeUnmount(() => { clearInterval(pollTimer); clearInterval(tickTimer) })
</script>
