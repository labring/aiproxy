// src/feature/group/components/GroupTokensTab.tsx
import { useState, useRef, useCallback } from 'react'
import { useTranslation } from 'react-i18next'
import {
    useReactTable,
    getCoreRowModel,
    ColumnDef,
} from '@tanstack/react-table'
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import { tokenApi } from '@/api/token'
import type { Token, TokenStatusRequest } from '@/types/token'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Badge } from '@/components/ui/badge'
import { StatusBadge } from '@/components/common/StatusBadge'
import { DisableReasonDialog } from '@/components/common/DisableReasonDialog'
import {
    MoreHorizontal, Power, PowerOff, Trash2, Plus, Copy, Settings, RefreshCcw, RefreshCw, Search, Pencil, Network
} from 'lucide-react'
import {
    DropdownMenu, DropdownMenuContent,
    DropdownMenuItem, DropdownMenuTrigger
} from '@/components/ui/dropdown-menu'
import { DataTable } from '@/components/table/motion-data-table'
import { ServerPagination } from '@/components/table/server-pagination'
import { TokenQuotaDialog } from '@/feature/token/components/TokenQuotaDialog'
import { RenameTokenDialog } from '@/feature/token/components/RenameTokenDialog'
import { TokenSubnetsDialog } from '@/feature/token/components/TokenSubnetsDialog'
import { RotateTokenDialog } from '@/feature/token/components/RotateTokenDialog'
import { DeleteTokenDialog } from '@/feature/token/components/DeleteTokenDialog'
import { CreateGroupTokenDialog } from './CreateGroupTokenDialog'
import { AnimatedIcon } from '@/components/ui/animation/components/animated-icon'
import { cn } from '@/lib/utils'
import { toast } from 'sonner'
import { useGroupTokenMetrics } from '@/feature/monitor/runtime-hooks'
import { format } from 'date-fns'
import { writeTextToClipboard } from '@/lib/clipboard'
import { isHashedToken } from '@/types/token'

// Mask API key - show prefix and last 4 chars
const maskApiKey = (key: string): string => {
    if (key.length <= 8) return key
    const prefix = key.slice(0, 6)
    const suffix = key.slice(-4)
    return `${prefix}****${suffix}`
}

// Calculate remaining quota
const calculateRemainingQuota = (token: Token): { total: number; period: number } => {
    const total = token.quota > 0 ? Math.max(0, token.quota - token.used_amount) : -1
    const periodUsed = token.used_amount - (token.period_last_update_amount || 0)
    const period = token.period_quota > 0 ? Math.max(0, token.period_quota - periodUsed) : -1
    return { total, period }
}

// Calculate next refresh time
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

// Format remaining time
const formatRemainingTime = (targetDate: Date): string => {
    const now = new Date()
    const diff = targetDate.getTime() - now.getTime()
    if (diff <= 0) return "Expired"
    const days = Math.floor(diff / (1000 * 60 * 60 * 24))
    const hours = Math.floor((diff % (1000 * 60 * 60 * 24)) / (1000 * 60 * 60))
    const minutes = Math.floor((diff % (1000 * 60 * 60)) / (1000 * 60))
    if (days > 0) return `${days}d ${hours}h`
    if (hours > 0) return `${hours}h ${minutes}m`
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

const EMPTY_TOKENS: Token[] = []

interface GroupTokensTabProps {
    groupId: string
    onNavigateDashboard?: (tokenName: string) => void
}

export function GroupTokensTab({ groupId, onNavigateDashboard }: GroupTokensTabProps) {
    const { t } = useTranslation()
    const queryClient = useQueryClient()
    const [tokenDialogOpen, setTokenDialogOpen] = useState(false)
    const [quotaDialogOpen, setQuotaDialogOpen] = useState(false)
    const [tokenToRename, setTokenToRename] = useState<Token | null>(null)
    const [tokenToLimit, setTokenToLimit] = useState<Token | null>(null)
    const [tokenToRotate, setTokenToRotate] = useState<Token | null>(null)
    const [tokenToDisable, setTokenToDisable] = useState<Token | null>(null)
    const [isDisabling, setIsDisabling] = useState(false)
    const [deleteDialogOpen, setDeleteDialogOpen] = useState(false)
    const [selectedToken, setSelectedToken] = useState<Token | null>(null)
    const [selectedTokenId, setSelectedTokenId] = useState<number | null>(null)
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

    // Get group tokens with pagination
    const {
        data,
        isLoading,
        refetch
    } = useQuery({
        queryKey: ['groupTokens', groupId, page, pageSize, searchKeyword],
        queryFn: () => tokenApi.getGroupTokens(groupId, page, pageSize, searchKeyword),
        enabled: !!groupId,
    })

    // Update token status: enabling takes effect at once, disabling asks for a reason first
    const statusMutation = useMutation({
        mutationFn: ({ id, status }: { id: number; status: TokenStatusRequest }) => {
            return tokenApi.updateTokenStatus(id, status)
        },
        onSuccess: () => {
            queryClient.invalidateQueries({ queryKey: ['groupTokens', groupId] })
            toast.success(t('common.success'))
        },
        onError: (err: Error) => {
            toast.error(err.message || 'Failed to update status')
        },
    })

    const tokens = data?.tokens ?? EMPTY_TOKENS
    const { data: runtimeMetrics } = useGroupTokenMetrics(groupId, !!groupId && tokens.length > 0)
    const openDeleteDialog = (id: number) => {
        setSelectedTokenId(id)
        setDeleteDialogOpen(true)
    }

    const openQuotaDialog = (token: Token) => {
        setSelectedToken(token)
        setQuotaDialogOpen(true)
    }

    const handleStatusChange = (token: Token) => {
        if (token.status === 2) {
            statusMutation.mutate({ id: token.id, status: { status: 1 } })
            return
        }
        setTokenToDisable(token)
    }

    const disableToken = (reason: string) => {
        if (!tokenToDisable) return
        setIsDisabling(true)
        statusMutation.mutate(
            { id: tokenToDisable.id, status: { status: 2, ban_reason: reason || undefined } },
            {
                onSuccess: () => setTokenToDisable(null),
                onSettled: () => setIsDisabling(false),
            },
        )
    }

    const copyToClipboard = (text: string) => {
        writeTextToClipboard(text).then(() => {
            toast.success(t('common.copied'))
        }).catch(() => {
            toast.error(t('common.copyFailed'))
        })
    }

    const refreshTokens = () => {
        setIsRefreshAnimating(true)
        refetch()
        setTimeout(() => setIsRefreshAnimating(false), 1000)
    }

    const columns: ColumnDef<Token>[] = [
        {
            accessorKey: 'name',
            header: () => <div className="font-medium py-3.5 whitespace-nowrap">{t("token.name")}</div>,
            cell: ({ row }) => <div className="font-medium">{row.original.name}</div>,
        },
        {
            accessorKey: 'key',
            header: () => <div className="font-medium py-3.5 whitespace-nowrap">{t("token.key")}</div>,
            cell: ({ row }) => {
                const hashed = isHashedToken(row.original)
                return (
                    <div className="flex items-center space-x-2">
                        <span
                            className="font-mono text-xs cursor-pointer hover:text-primary transition-colors"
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
                                size="sm"
                                className="h-8 w-8 p-0"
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
                const metric = runtimeMetrics?.tokens?.[row.original.name]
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
                                <span className={cn(remaining.total < token.quota * 0.1 ? "text-destructive" : "text-emerald-600")}>
                                    {remaining.total.toFixed(2)}
                                </span>
                            </div>
                        )}
                        {token.period_quota > 0 && (
                            <div className="flex items-center gap-1">
                                <span className="text-muted-foreground">{t("token.quota.period")}:</span>
                                <span className={cn(remaining.period < token.period_quota * 0.1 ? "text-destructive" : "text-emerald-600")}>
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
            cell: ({ row }) => (
                <div
                    className={cn(onNavigateDashboard && "cursor-pointer hover:text-primary transition-colors")}
                    onClick={() => {
                        if (onNavigateDashboard) {
                            onNavigateDashboard(row.original.name)
                        }
                    }}
                >
                    ${(row.original.used_amount || 0).toFixed(4)}
                </div>
            ),
        },
        {
            accessorKey: 'request_count',
            header: () => <div className="font-medium py-3.5 whitespace-nowrap">{t("token.requestCount")}</div>,
            cell: ({ row }) => (
                <div
                    className={cn(onNavigateDashboard && "cursor-pointer hover:text-primary transition-colors")}
                    onClick={() => {
                        if (onNavigateDashboard) {
                            onNavigateDashboard(row.original.name)
                        }
                    }}
                >
                    {row.original.request_count.toLocaleString()}
                </div>
            ),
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
                        <DropdownMenuItem onClick={() => openQuotaDialog(row.original)}>
                            <Settings className="mr-2 h-4 w-4" />
                            {t("token.quota.configure")}
                        </DropdownMenuItem>
                        <DropdownMenuItem
                            onSelect={() => handleStatusChange(row.original)}
                            disabled={statusMutation.isPending}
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
                            className="text-destructive"
                        >
                            <Trash2 className="mr-2 h-4 w-4" />
                            {t("token.delete")}
                        </DropdownMenuItem>
                    </DropdownMenuContent>
                </DropdownMenu>
            ),
        },
    ]

    const table = useReactTable({
        data: tokens,
        columns,
        getCoreRowModel: getCoreRowModel(),
        manualPagination: true,
    })

    return (
        <>
            <div className="flex flex-col h-full">
                {/* Action buttons */}
                <div className="flex items-center justify-end mb-2">
                    <div className="flex gap-2">
                        <div className="relative">
                            <Search className="absolute left-2.5 top-1/2 -translate-y-1/2 h-3.5 w-3.5 text-muted-foreground" />
                            <Input
                                placeholder={t("common.search")}
                                value={searchInput}
                                onChange={(e) => handleSearchChange(e.target.value)}
                                className="h-8 w-40 pl-8 text-sm"
                            />
                        </div>
                        <Button
                            variant="outline"
                            size="sm"
                            onClick={refreshTokens}
                            className="flex items-center gap-1.5 h-8"
                        >
                            <AnimatedIcon animationVariant="continuous-spin" isAnimating={isRefreshAnimating} className="h-3.5 w-3.5">
                                <RefreshCcw className="h-3.5 w-3.5" />
                            </AnimatedIcon>
                            {t("token.refresh")}
                        </Button>
                        <Button
                            size="sm"
                            onClick={() => setTokenDialogOpen(true)}
                            className="flex items-center gap-1 h-8"
                        >
                            <Plus className="h-3.5 w-3.5" />
                            {t("token.add")}
                        </Button>
                    </div>
                </div>

                {/* Table */}
                <div className="flex-1 overflow-hidden flex flex-col">
                    <div className="overflow-auto flex-1">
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

                    {/* Pagination */}
                    <ServerPagination
                        page={page}
                        pageSize={pageSize}
                        total={data?.total}
                        onPageChange={setPage}
                        onPageSizeChange={(size) => { setPageSize(size); setPage(1) }}
                    />
                </div>
            </div>

            {/* Create token dialog */}
            <CreateGroupTokenDialog
                open={tokenDialogOpen}
                onOpenChange={setTokenDialogOpen}
                groupId={groupId}
                onCreated={() => refetch()}
            />

            {tokenToRename && (
                <RenameTokenDialog key={tokenToRename.id} token={tokenToRename} onClose={() => setTokenToRename(null)} />
            )}

            {tokenToLimit && (
                <TokenSubnetsDialog key={`subnets-${tokenToLimit.id}`} token={tokenToLimit} onClose={() => setTokenToLimit(null)} />
            )}

            {tokenToRotate && (
                <RotateTokenDialog
                    key={`rotate-${tokenToRotate.id}`}
                    token={tokenToRotate}
                    group={groupId}
                    onClose={() => setTokenToRotate(null)}
                />
            )}

            {/* Token quota dialog */}
            <TokenQuotaDialog
                open={quotaDialogOpen}
                onOpenChange={setQuotaDialogOpen}
                token={selectedToken}
            />

            {/* Delete token dialog */}
            <DeleteTokenDialog
                open={deleteDialogOpen}
                onOpenChange={setDeleteDialogOpen}
                tokenId={selectedTokenId}
                onDeleted={() => {
                    setSelectedTokenId(null)
                    refetch()
                }}
            />

            {/* Disable reason dialog */}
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
        </>
    )
}
