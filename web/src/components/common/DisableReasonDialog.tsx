import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
    Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle,
} from '@/components/ui/dialog'
import { Button } from '@/components/ui/button'
import { Textarea } from '@/components/ui/textarea'
import { Label } from '@/components/ui/label'

// 与接口接受的最长原因一致
const MAX_REASON_LENGTH = 255

interface DisableReasonDialogProps {
    title: string
    confirmText: string
    // 请求进行中
    submitting?: boolean
    onSubmit: (reason: string) => void
    onClose: () => void
}

export function DisableReasonDialog({
    title,
    confirmText,
    submitting = false,
    onSubmit,
    onClose,
}: DisableReasonDialogProps) {
    const { t } = useTranslation()
    const inputId = useId()
    const [reason, setReason] = useState('')

    return (
        <Dialog open onOpenChange={(open) => { if (!open && !submitting) onClose() }}>
            <DialogContent className="sm:max-w-[425px]">
                <DialogHeader>
                    <DialogTitle>{title}</DialogTitle>
                    <DialogDescription>{t('common.disableReasonHint')}</DialogDescription>
                </DialogHeader>
                <form className="space-y-4" onSubmit={(event) => {
                    event.preventDefault()
                    if (!submitting) onSubmit(reason.trim())
                }}>
                    <div className="space-y-2">
                        <Label htmlFor={inputId}>{t('common.banReason')}</Label>
                        <Textarea
                            id={inputId}
                            value={reason}
                            autoFocus
                            maxLength={MAX_REASON_LENGTH}
                            disabled={submitting}
                            placeholder={t('common.optional')}
                            onChange={(event) => setReason(event.target.value)}
                        />
                    </div>
                    <DialogFooter>
                        <Button type="button" variant="outline" disabled={submitting} onClick={onClose}>
                            {t('common.cancel')}
                        </Button>
                        <Button type="submit" disabled={submitting}>
                            {submitting ? t('common.loading') : confirmText}
                        </Button>
                    </DialogFooter>
                </form>
            </DialogContent>
        </Dialog>
    )
}
