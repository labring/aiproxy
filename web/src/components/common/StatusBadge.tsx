import { useTranslation } from 'react-i18next'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import { cn } from '@/lib/utils'

export function StatusBadge({
    enabled,
    label,
    reason,
}: {
    enabled: boolean
    label?: string
    // 禁用原因，鼠标悬停或聚焦时显示
    reason?: string
}) {
    const { t } = useTranslation()
    const badge = (
        <span
            className={cn(
                'inline-flex items-center gap-1.5 whitespace-nowrap text-xs font-medium',
                enabled
                    ? 'text-emerald-700 dark:text-emerald-400'
                    : 'text-muted-foreground',
            )}
        >
            <span
                className={cn(
                    'size-1.5 shrink-0 rounded-full',
                    enabled ? 'bg-emerald-500' : 'bg-muted-foreground/50',
                )}
            />
            {label ?? t(enabled ? 'token.enabled' : 'token.disabled')}
        </span>
    )

    if (enabled || !reason) {
        return badge
    }

    return (
        <Tooltip>
            <TooltipTrigger asChild>
                <span tabIndex={0} className="cursor-help underline decoration-dotted underline-offset-4">
                    {badge}
                </span>
            </TooltipTrigger>
            <TooltipContent className="max-w-xs whitespace-pre-wrap text-left">
                <p className="font-medium">{t('common.banReason')}</p>
                <p>{reason}</p>
            </TooltipContent>
        </Tooltip>
    )
}
