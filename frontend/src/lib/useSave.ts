import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { ApiError } from '../api/client'

/** บันทึกฟอร์มพร้อม Idempotency-Key ที่ผูกกับเนื้อหา กดซ้ำด้วยข้อมูลเดิมได้เอกสารเดิม แก้ข้อมูลแล้วส่งใหม่ถือเป็นคำขอใหม่ */
export function useSave<Body, Saved>(request: (body: Body, idempotencyKey: string) => Promise<Saved>, onSaved: (saved: Saved) => void) {
  const client = useQueryClient()
  const [attempt, setAttempt] = useState({ content: '', key: '' })
  const mutation = useMutation({
    mutationFn: ({ body, key }: { body: Body; key: string }) => request(body, key),
    onSuccess: async (saved) => {
      await client.invalidateQueries()
      onSaved(saved)
    },
  })
  return {
    save: (body: Body) => {
      const content = JSON.stringify(body)
      const next = attempt.content === content ? attempt : { content, key: crypto.randomUUID() }
      setAttempt(next)
      mutation.mutate({ body, key: next.key })
    },
    isPending: mutation.isPending,
    error: mutation.error,
    fields: mutation.error instanceof ApiError ? mutation.error.fields : ({} as Record<string, string>),
  }
}

/** คำสั่งบนเอกสาร เช่น ส่งอนุมัติ โหลดข้อมูลใหม่ทั้งเมื่อสำเร็จและเมื่อถูกปฏิเสธ */
export function useAction<Input>(request: (input: Input) => Promise<unknown>) {
  const client = useQueryClient()
  return useMutation({ mutationFn: request, onSettled: () => client.invalidateQueries() })
}
