/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { useNavigate } from '@tanstack/react-router'
import { AlertTriangle } from 'lucide-react'
import { useEffect, useId, useState } from 'react'
import { Trans, useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { SecureVerificationDialog } from '@/features/auth/secure-verification'
import { deleteUserAccount } from '@/features/profile/api'
import { clearAuthentication } from '@/lib/api'
import { formatQuota } from '@/lib/format'
import { useAuthStore } from '@/stores/auth-store'
import { useSystemConfigStore } from '@/stores/system-config-store'

import { useAccountSecurity } from '../../hooks/use-account-security'

interface DeleteAccountDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  username: string
}

export function DeleteAccountDialog(props: DeleteAccountDialogProps) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const confirmationId = useId()
  const forfeitConsentId = useId()
  const [confirmation, setConfirmation] = useState('')
  const [acknowledgedForfeit, setAcknowledgedForfeit] = useState(false)
  const user = useAuthStore((state) => state.auth.user)
  const currencyConfig = useSystemConfigStore((state) => state.config.currency)
  const security = useAccountSecurity()
  const cancel = security.cancel
  void currencyConfig

  const remainingQuota = Number(user?.quota ?? 0)
  const hasRemainingBalance = remainingQuota > 0
  const formattedBalance = formatQuota(remainingQuota)

  useEffect(() => {
    setConfirmation('')
    setAcknowledgedForfeit(false)
    if (!props.open) cancel()
  }, [props.open, props.username, security.sessionKey, cancel])

  const handleOpenChange = (open: boolean) => {
    if (!open) {
      security.cancel()
      setConfirmation('')
      setAcknowledgedForfeit(false)
    }
    props.onOpenChange(open)
  }

  const handleDelete = async () => {
    if (confirmation !== props.username || !acknowledgedForfeit) return
    const result = await security.run(async (signal) => {
      const proof = await security.verify(
        { scope: 'account.delete', title: t('Delete Account') },
        signal
      )
      return deleteUserAccount(proof, signal)
    })
    if (!result) return
    toast.success(t('Account deleted successfully'))
    props.onOpenChange(false)
    clearAuthentication()
    navigate({ to: '/sign-in' })
  }

  return (
    <>
      <ConfirmDialog
        open={props.open && !security.showVerification}
        onOpenChange={handleOpenChange}
        title={t('Delete Account')}
        desc={t(
          'This action cannot be undone. Your account and profile data will be permanently deleted, while transaction, invoice, and audit records required by law will be retained.'
        )}
        confirmText={security.pending ? t('Deleting...') : t('Delete Account')}
        destructive
        disabled={
          confirmation !== props.username ||
          !acknowledgedForfeit ||
          security.pending
        }
        isLoading={security.pending}
        handleConfirm={handleDelete}
      >
        <Alert variant='destructive'>
          <AlertTriangle className='size-4' />
          <AlertDescription className='space-y-1'>
            <p>{t('Warning: This action is permanent and irreversible!')}</p>
            {hasRemainingBalance && (
              <p>
                {t(
                  'Your current wallet balance is {{balance}}. Deleting your account will permanently forfeit any unused balance and cancel active subscriptions.',
                  { balance: formattedBalance }
                )}
              </p>
            )}
            <p>
              <a
                href='/refund-policy'
                target='_blank'
                rel='noopener noreferrer'
                className='underline underline-offset-4'
              >
                {t('Refund Policy')}
              </a>
            </p>
          </AlertDescription>
        </Alert>
        <div className='border-border/60 bg-muted/40 flex items-start gap-2.5 rounded-md border p-3'>
          <Checkbox
            id={forfeitConsentId}
            checked={acknowledgedForfeit}
            onCheckedChange={(checked) =>
              setAcknowledgedForfeit(checked === true)
            }
            disabled={security.pending}
            className='mt-0.5'
          />
          <Label
            htmlFor={forfeitConsentId}
            className='text-muted-foreground text-xs leading-5 font-normal'
          >
            {t(
              'I understand that unused balance and active subscriptions will be forfeited upon deletion'
            )}
          </Label>
        </div>
        <div className='space-y-2'>
          <Label htmlFor={confirmationId}>
            <Trans
              t={t}
              i18nKey='Type <username/> to confirm'
              components={{ username: <strong>{props.username}</strong> }}
            />
          </Label>
          <Input
            id={confirmationId}
            type='text'
            value={confirmation}
            onChange={(event) => setConfirmation(event.target.value)}
            disabled={security.pending}
            placeholder={props.username}
            autoComplete='off'
          />
        </div>
      </ConfirmDialog>
      <SecureVerificationDialog {...security.verificationDialogProps} />
    </>
  )
}
