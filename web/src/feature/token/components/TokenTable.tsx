import { StatusBadge } from '@/components/common/StatusBadge'
import { DisableReasonDialog } from '@/components/common/DisableReasonDialog'
// src/feature/token/components/TokenTable.tsx
import { useState, useCallback, useMemo } from 'react'
import {
    useReactTable,
    getCoreRowModel,
    ColumnDef,
} from '@tanstack/react-table'
import { useTokens, useUpdateTokenStatus } from '../hooks'
import { Token } from '@/types/token'
import { Button } from '@/components/ui/button'
import {
    MoreHorizontal, Trash2, RefreshCcw,
    PowerOff, Power, Copy, Settings, Search, Pencil, Network, RefreshCw
} from 'lucide-react'
import {
    DropdownMenu, DropdownMenuContent,
    DropdownMenuItem, DropdownMenuTrigger
} from '@/components/ui/dropdown-menu'
import { Input } from '@/components/ui/input'
import { TokenQuotaDialog } from './TokenQuotaDialog'
import { RenameTokenDialog } from './RenameTokenDialog'
import { TokenSubnetsDialog } from './TokenSubnetsDialog'
import { RotateTokenDialog } from './RotateTokenDialog'
import { DataTable } from '@/components/table/motion-data-table'
import { ServerPagination } from '@/components/table/server-pagination'
import { DeleteTokenDialog } from './DeleteTokenDialog'
import { useTranslation } from 'react-i18next'
import { AnimatedIcon } from '@/components/ui/animation/components/animated-icon'
import { AnimatedButton } from '@/components/ui/animation/components/animated-button'
import { Badge } from '@/components/ui/badge'
import { toast } from 'sonner'
import { cn } from '@/lib/utils'
import { GroupDialog } from '@/feature/group/components/GroupDialog'
import { useRef } from 'react'
import { useBatchGroupTokenMetrics } from '@/feature/monitor/runtime-hooks'
import { format } from 'date-fns'
import { writeTextToClipboard } from '@/lib/clipboard'
import { isHashedToken } from '@/types/token'

// 遮蔽 API Key，只显示前缀和最后4位
const maskApiKey = (key: string): string => {
    if (key.length <= 8) return key
    const prefix = key.slice(0, 6)
    const suffix = key.slice(-4)
    return `${prefix}****${suffix}`
}

// 计算剩余额度
const calculateRemainingQuota = (token: Token): { total: number; period: number } => {
    const total = token.quota > 0 ? Math.max(0, token.quota - token.used_amount) : -1
    const periodUsed = token.used_amount - (token.period_last_update_amount || 0)
    const period = token.period_quota > 0 ? Math.max(0, token.period_quota - periodUsed) : -1
    return { total, period }
}

// 计算下次刷新时间
const calculateNextRefreshTime = (token: Token): Date | null => {
    if (!token.period_quota || token.period_quota <= 0 || !token.period_last_update_time) {
        return null
    }

    const lastUpdate = new Date(token.period_last_update_time)

    switch (token.period_type) {
        case 'daily': {
            const nextDay = new Date(lastUpdate)
            nextDay.setDate(nextDay.getDate() + 1)
            return nextDay
        }
        case 'weekly': {
            const nextWeek = new Date(lastUpdate)
            nextWeek.setDate(nextWeek.getDate() + 7)
            return nextWeek
        }
        case 'monthly':
        default: {
            const nextMonth = new Date(lastUpdate)
            nextMonth.setMonth(nextMonth.getMonth() + 1)
            return nextMonth
        }
    }
}

// 格式化剩余时间
const formatRemainingTime = (targetDate: Date): string => {
    const now = new Date()
    const diff = targetDate.getTime() - now.getTime()

    if (diff <= 0) {
        return "Expired"
    }

    const days = Math.floor(diff / (1000 * 60 * 60 * 24))
    const hours = Math.floor((diff % (1000 * 60 * 60 * 24)) / (1000 * 60 * 60))
    const minutes = Math.floor((diff % (1000 * 60 * 60)) / (1000 * 60))

    if (days > 0) {
        return `${days}d ${hours}h`
    }
    if (hours > 0) {
        return `${hours}h ${minutes}m`
    }
    return `${minutes}m`
}

const formatTimestamp = (timestamp: number): string => {
    if (!timestamp) return '-'
    return format(new Date(timestamp), 'yyyy-MM-dd HH:mm')
}

const formatAccessedAt = (timestamp: number, neverLabel: string): string => {
    if (!timestamp || timestamp <= 0) return neverLabel
    return format(new Date(timestamp), 'yyyy-MM-dd HH:mm')
}

export function TokenTable() {
    const { t } = useTranslation()

    // 状态管理
    const [deleteDialogOpen, setDeleteDialogOpen] = useState(false)
    const [quotaDialogOpen, setQuotaDialogOpen] = useState(false)
    const [tokenToRename, setTokenToRename] = useState<Token | null>(null)
    const [tokenToLimit, setTokenToLimit] = useState<Token | null>(null)
    const [tokenToRotate, setTokenToRotate] = useState<Token | null>(null)
    const [tokenToDisable, setTokenToDisable] = useState<Token | null>(null)
    const [isDisabling, setIsDisabling] = useState(false)
    const [selectedTokenId, setSelectedTokenId] = useState<number | null>(null)
    const [selectedToken, setSelectedToken] = useState<Token | null>(null)
    const [groupDialogOpen, setGroupDialogOpen] = useState(false)
    const [selectedGroupId, setSelectedGroupId] = useState<string | null>(null)
    const [groupDialogTab, setGroupDialogTab] = useState<string>('dashboard')
    const [groupDialogTokenName, setGroupDialogTokenName] = useState<string | undefined>(undefined)
    const [isRefreshAnimating, setIsRefreshAnimating] = useState(false)
    const [searchInput, setSearchInput] = useState('')
    const [searchKeyword, setSearchKeyword] = useState<string | undefined>(undefined)
    const searchTimerRef = useRef<ReturnType<typeof setTimeout>>(null)
    const [page, setPage] = useState(1)
    const [pageSize, setPageSize] = useState(20)

    const handleSearchChange = useCallback((value: string) => {
        setSearchInput(value)
        if (searchTimerRef.current) clearTimeout(searchTimerRef.current)
        searchTimerRef.current = setTimeout(() => {
            setSearchKeyword(value || undefined)
            setPage(1)
        }, 300)
    }, [])

    // 获取Token列表
    const {
        data,
        isLoading,
        refetch
    } = useTokens(page, pageSize, searchKeyword)

    // 更新Token状态
    const { updateStatus, isLoading: isStatusUpdating } = useUpdateTokenStatus()

    const tokens = useMemo(() => data?.tokens || [], [data?.tokens])
    const runtimeItems = useMemo(
        () =>
            tokens
                .filter((token) => token.group && token.name)
                .map((token) => ({
                    group: token.group,
                    token_name: token.name,
                })),
        [tokens],
    )
    const { data: runtimeMetrics } = useBatchGroupTokenMetrics(
        runtimeItems,
        runtimeItems.length > 0,
    )
    const runtimeMetricsMap = useMemo(() => {
        const map: Record<string, { rpm: number; tpm: number; rps: number; tps: number }> = {}
        for (const item of runtimeMetrics?.items || []) {
            map[`${item.group}\0${item.token_name}`] = item
        }
        return map
    }, [runtimeMetrics])

    // 打开删除对话框
    const openDeleteDialog = (id: number) => {
        setSelectedTokenId(id)
        setDeleteDialogOpen(true)
    }

    // 打开限额配置对话框
    const openQuotaDialog = (token: Token) => {
        setSelectedToken(token)
        setQuotaDialogOpen(true)
    }

    // 更新Token状态：启用直接生效，禁用先填写原因
    const handleStatusChange = (token: Token) => {
        if (token.status === 2) {
            updateStatus({ id: token.id, status: { status: 1 } })
            return
        }
        setTokenToDisable(token)
    }

    const disableToken = (reason: string) => {
        if (!tokenToDisable) return
        setIsDisabling(true)
        updateStatus(
            { id: tokenToDisable.id, status: { status: 2, ban_reason: reason || undefined } },
            {
                onSuccess: () => setTokenToDisable(null),
                onSettled: () => setIsDisabling(false),
            },
        )
    }

    // 复制Token到剪贴板
    const copyToClipboard = (text: string) => {
        writeTextToClipboard(text).then(() => {
            toast.success(t('common.copied'))
        }).catch(() => {
            toast.error(t('common.copyFailed'))
        })
    }

    // 刷新Token列表
    const refreshTokens = () => {
        setIsRefreshAnimating(true)
        refetch()
        setTimeout(() => {
            setIsRefreshAnimating(false)
        }, 1000)
    }

    // 表格列定义

    const columns: ColumnDef<Token>[] = useMemo(() => [
        {
            accessorKey: 'name',
            header: () => <div className="font-medium py-3.5 whitespace-nowrap">{t("token.name")}</div>,
            cell: ({ row }) => {
                const group = row.original.group
                return (
                    <div
                        className={cn("font-medium", group && "cursor-pointer hover:text-primary hover:underline underline-offset-4 transition-colors")}
                        onClick={() => {
                            if (group) {
                                setGroupDialogTab('tokens')
                                setGroupDialogTokenName(undefined)
                                setSelectedGroupId(group)
                                setGroupDialogOpen(true)
                            }
                        }}
                    >
                        {row.original.name}
                    </div>
                )
            },
        },
        {
            accessorKey: 'group',
            header: () => <div className="font-medium py-3.5 whitespace-nowrap">{t("token.group")}</div>,
            cell: ({ row }) => {
                const group = row.original.group
                if (!group) return <div className="text-sm text-muted-foreground">-</div>
                return (
                    <div
                        className="text-sm text-muted-foreground cursor-pointer hover:text-primary hover:underline"
                        onClick={() => {
                            setGroupDialogTab('tokens')
                            setSelectedGroupId(group)
                            setGroupDialogOpen(true)
                        }}
                    >
                        {group}
                    </div>
                )
            },
        },
        {
            accessorKey: 'key',
            header: () => <div className="font-medium py-3.5 whitespace-nowrap">{t("token.key")}</div>,
            cell: ({ row }) => {
                const hashed = isHashedToken(row.original)
                return (
                    <div className="flex items-center space-x-2">
                        <span
                            className="font-mono cursor-pointer hover:text-primary transition-colors"
                            title={hashed ? t("token.hashedKey") : undefined}
                            onClick={() => {
                                if (!hashed) copyToClipboard(row.original.key)
                            }}
                        >
                            {hashed ? row.original.key_preview : maskApiKey(row.original.key)}
                        </span>
                        {!hashed && (
                            <Button
                                variant="ghost"
                                size="icon"
                                className="size-8 shrink-0"
                                aria-label={t("token.copyKey")}
                                title={t("token.copyKey")}
                                onClick={() => copyToClipboard(row.original.key)}
                            >
                                <Copy className="h-3.5 w-3.5" />
                            </Button>
                        )}
                        {hashed && (
                            <Badge variant="secondary" className="text-xs">{t("token.hashModeBadge")}</Badge>
                        )}
                    </div>
                )
            },
        },
        {
            id: 'runtime',
            header: () => <div className="font-medium py-3.5 whitespace-nowrap">{t("common.runtime")}</div>,
            cell: ({ row }) => {
                const metric = runtimeMetricsMap[`${row.original.group}\0${row.original.name}`]
                if (!metric) {
                    return <div className="text-muted-foreground text-sm">-</div>
                }
                return (
                    <div className="flex flex-wrap gap-1">
                        <Badge variant="outline" className="text-xs">RPM {metric.rpm.toLocaleString()}</Badge>
                        <Badge variant="outline" className="text-xs">TPM {metric.tpm.toLocaleString()}</Badge>
                    </div>
                )
            },
        },
        {
            accessorKey: 'quota',
            header: () => <div className="font-medium py-3.5 whitespace-nowrap">{t("token.quota.remainingQuota")}</div>,
            cell: ({ row }) => {
                const token = row.original
                const remaining = calculateRemainingQuota(token)

                if (remaining.total < 0 && remaining.period < 0) {
                    return (
                        <span
                            className="text-muted-foreground text-sm cursor-pointer hover:text-primary transition-colors"
                            onClick={() => openQuotaDialog(token)}
                        >
                            {t("token.quota.unlimited")}
                        </span>
                    )
                }

                return (
                    <div
                        className="text-sm space-y-1 cursor-pointer hover:text-primary transition-colors"
                        onClick={() => openQuotaDialog(token)}
                    >
                        {token.quota > 0 && (
                            <div className="flex items-center gap-1">
                                <span className="text-muted-foreground">{t("token.quota.total")}:</span>
                                <span className={cn(
                                    remaining.total < token.quota * 0.1 ? "text-destructive" : "text-emerald-600"
                                )}>
                                    {remaining.total.toFixed(2)}
                                </span>
                            </div>
                        )}
                        {token.period_quota > 0 && (
                            <div className="flex items-center gap-1">
                                <span className="text-muted-foreground">{t("token.quota.period")}:</span>
                                <span className={cn(
                                    remaining.period < token.period_quota * 0.1 ? "text-destructive" : "text-emerald-600"
                                )}>
                                    {remaining.period.toFixed(2)}
                                </span>
                            </div>
                        )}
                    </div>
                )
            },
        },
        {
            accessorKey: 'period_reset',
            header: () => <div className="font-medium py-3.5 whitespace-nowrap">{t("token.quota.nextRefresh")}</div>,
            cell: ({ row }) => {
                const token = row.original
                const nextRefresh = calculateNextRefreshTime(token)

                if (!nextRefresh) {
                    return (
                        <span
                            className="text-muted-foreground text-sm cursor-pointer hover:text-primary transition-colors"
                            onClick={() => openQuotaDialog(token)}
                        >
                            -
                        </span>
                    )
                }

                return (
                    <span
                        className="text-sm cursor-pointer hover:text-primary transition-colors"
                        onClick={() => openQuotaDialog(token)}
                    >
                        {formatRemainingTime(nextRefresh)}
                    </span>
                )
            },
        },
        {
            accessorKey: 'used_amount',
            header: () => <div className="font-medium py-3.5 whitespace-nowrap">{t("token.usedAmount")}</div>,
            cell: ({ row }) => {
                const group = row.original.group
                return (
                    <div
                        className={cn(group && "cursor-pointer hover:text-primary transition-colors")}
                        onClick={() => {
                            if (group) {
                                setGroupDialogTab('dashboard')
                                setGroupDialogTokenName(row.original.name)
                                setSelectedGroupId(group)
                                setGroupDialogOpen(true)
                            }
                        }}
                    >
                        ${(row.original.used_amount || 0).toFixed(4)}
                    </div>
                )
            },
        },
        {
            accessorKey: 'request_count',
            header: () => <div className="font-medium py-3.5 whitespace-nowrap">{t("token.requestCount")}</div>,
            cell: ({ row }) => {
                const group = row.original.group
                return (
                    <div
                        className={cn(group && "cursor-pointer hover:text-primary transition-colors")}
                        onClick={() => {
                            if (group) {
                                setGroupDialogTab('dashboard')
                                setGroupDialogTokenName(row.original.name)
                                setSelectedGroupId(group)
                                setGroupDialogOpen(true)
                            }
                        }}
                    >
                        {row.original.request_count.toLocaleString()}
                    </div>
                )
            },
        },
        {
            accessorKey: 'created_at',
            header: () => <div className="font-medium py-3.5 whitespace-nowrap">{t("token.createdAt")}</div>,
            cell: ({ row }) => (
                <div className="text-sm text-muted-foreground">
                    {formatTimestamp(row.original.created_at)}
                </div>
            ),
        },
        {
            accessorKey: 'expired_at',
            header: () => <div className="font-medium py-3.5 whitespace-nowrap">{t("token.expiredAt")}</div>,
            cell: ({ row }) => {
                const expiredAt = row.original.expired_at
                if (!expiredAt) {
                    return <div className="text-sm text-muted-foreground">-</div>
                }
                const expired = expiredAt <= Date.now()
                return (
                    <div className={cn("text-sm", expired ? "text-destructive" : "text-muted-foreground")}>
                        {formatTimestamp(expiredAt)}{expired ? ` (${t("token.expired")})` : ''}
                    </div>
                )
            },
        },
        {
            accessorKey: 'accessed_at',
            header: () => <div className="font-medium py-3.5 whitespace-nowrap">{t("token.accessedAt")}</div>,
            cell: ({ row }) => (
                <div className="text-sm text-muted-foreground">
                    {formatAccessedAt(row.original.accessed_at, t("token.never"))}
                </div>
            ),
        },
        {
            accessorKey: 'status',
            header: () => <div className="font-medium py-3.5 whitespace-nowrap">{t("token.status")}</div>,
            cell: ({ row }) => (
                <StatusBadge enabled={row.original.status !== 2} reason={row.original.ban_reason} />
            ),
        },
        {
            id: 'actions',
            cell: ({ row }) => (
                <DropdownMenu>
                    <DropdownMenuTrigger asChild>
                        <Button variant="ghost" size="icon" aria-label={t("ui.actions")}>
                            <MoreHorizontal className="h-4 w-4" />
                        </Button>
                    </DropdownMenuTrigger>
                    <DropdownMenuContent align="end">
                        <DropdownMenuItem onSelect={() => setTokenToRename(row.original)}>
                            <Pencil className="mr-2 h-4 w-4" />
                            {t('token.rename')}
                        </DropdownMenuItem>
                        <DropdownMenuItem onSelect={() => setTokenToLimit(row.original)}>
                            <Network className="mr-2 h-4 w-4" />
                            {t('token.ipLimit')}
                        </DropdownMenuItem>
                        <DropdownMenuItem
                            onClick={() => copyToClipboard(row.original.key)}
                            disabled={isHashedToken(row.original)}
                        >
                            <Copy className="mr-2 h-4 w-4" />
                            {t("token.copyKey")}
                        </DropdownMenuItem>
                        <DropdownMenuItem onSelect={() => setTokenToRotate(row.original)}>
                            <RefreshCw className="mr-2 h-4 w-4" />
                            {t("token.rotate")}
                        </DropdownMenuItem>
                        <DropdownMenuItem
                            onClick={() => openQuotaDialog(row.original)}
                        >
                            <Settings className="mr-2 h-4 w-4" />
                            {t("token.quota.configure")}
                        </DropdownMenuItem>
                        <DropdownMenuItem
                            onSelect={() => handleStatusChange(row.original)}
                            disabled={isStatusUpdating}
                        >
                            {row.original.status === 2 ? (
                                <>
                                    <Power className="mr-2 h-4 w-4 text-emerald-600 dark:text-emerald-500" />
                                    {t("token.enable")}
                                </>
                            ) : (
                                <>
                                    <PowerOff className="mr-2 h-4 w-4 text-yellow-600 dark:text-yellow-500" />
                                    {t("token.disable")}
                                </>
                            )}
                        </DropdownMenuItem>
                        <DropdownMenuItem
                            onClick={() => openDeleteDialog(row.original.id)}
                        >
                            <Trash2 className="mr-2 h-4 w-4 text-red-600 dark:text-red-500" />
                            {t("token.delete")}
                        </DropdownMenuItem>
                    </DropdownMenuContent>
                </DropdownMenu>
            ),
        },
    ], [t, isStatusUpdating, runtimeMetricsMap])

    // 初始化表格
    const table = useReactTable({
        data: tokens,
        columns,
        getCoreRowModel: getCoreRowModel(),
        manualPagination: true,
    })

    return (
        <>
            <section className="resource-page">
                {/* 标题和操作按钮 */}
                <div className="contents">
                <div className="resource-header">
                    <h2 className="text-lg font-semibold text-foreground">
                        {t("token.management")}
                    </h2>
                    <div className="resource-actions">
                        <div className="relative">
                            <Search className="absolute left-2.5 top-1/2 -translate-y-1/2 h-4 w-4 text-muted-foreground" />
                            <Input
                                placeholder={t("common.search")}
                                value={searchInput}
                                onChange={(e) => handleSearchChange(e.target.value)}
                                className="h-9 w-full pl-8 sm:w-56"
                            />
                        </div>
                        <AnimatedButton>
                            <Button
                                variant="outline"
                                size="sm"
                                onClick={refreshTokens}
                                className="flex items-center gap-2 justify-center"
                            >
                                <AnimatedIcon animationVariant="continuous-spin" isAnimating={isRefreshAnimating} className="h-4 w-4">
                                    <RefreshCcw className="h-4 w-4" />
                                </AnimatedIcon>
                                {t("token.refresh")}
                            </Button>
                        </AnimatedButton>
                    </div>
                </div>
                </div>

                {/* 表格容器 */}
                <div className="resource-table">
                    <div className="resource-table-body">
                        <DataTable
                            table={table}
                            loadingStyle="skeleton"
                            columns={columns}
                            isLoading={isLoading}
                            fixedHeader={true}
                            animatedRows={true}
                            showScrollShadows={true}
                        />
                    </div>

                    {/* 分页 */}
                    <ServerPagination
                        page={page}
                        pageSize={pageSize}
                        total={data?.total}
                        onPageChange={setPage}
                        onPageSizeChange={(size) => { setPageSize(size); setPage(1) }}
                    />
                </div>
            </section>

            {tokenToRename && (
                <RenameTokenDialog key={tokenToRename.id} token={tokenToRename} onClose={() => setTokenToRename(null)} />
            )}

            {tokenToLimit && (
                <TokenSubnetsDialog key={`subnets-${tokenToLimit.id}`} token={tokenToLimit} onClose={() => setTokenToLimit(null)} />
            )}

            {tokenToRotate && (
                <RotateTokenDialog key={`rotate-${tokenToRotate.id}`} token={tokenToRotate} onClose={() => setTokenToRotate(null)} />
            )}

            {/* 禁用原因对话框 */}
            {tokenToDisable && (
                <DisableReasonDialog
                    key={`disable-${tokenToDisable.id}`}
                    title={t('token.disableTitle', { name: tokenToDisable.name })}
                    confirmText={t('token.disable')}
                    submitting={isDisabling}
                    onSubmit={disableToken}
                    onClose={() => setTokenToDisable(null)}
                />
            )}

            {/* Token限额配置对话框 */}
            <TokenQuotaDialog
                open={quotaDialogOpen}
                onOpenChange={setQuotaDialogOpen}
                token={selectedToken}
            />

            {/* 删除Token对话框 */}
            <DeleteTokenDialog
                open={deleteDialogOpen}
                onOpenChange={setDeleteDialogOpen}
                tokenId={selectedTokenId}
                onDeleted={() => setSelectedTokenId(null)}
            />

            {/* Group详情对话框 */}
            <GroupDialog
                open={groupDialogOpen}
                onOpenChange={setGroupDialogOpen}
                groupId={selectedGroupId}
                initialTab={groupDialogTab}
                initialTokenName={groupDialogTokenName}
            />
        </>
    )
}
