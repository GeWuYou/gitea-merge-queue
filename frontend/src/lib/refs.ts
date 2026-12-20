const REF_PREFIX_CANDIDATE = 'B'

export function formatCandidateRef(id: number, prefix = REF_PREFIX_CANDIDATE): string {
  return `${prefix}-${id}`
}
