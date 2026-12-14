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
import { Link } from '@tanstack/react-router'
import { Fragment, useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { HtmlContent } from '@/components/html-content'
import { useStatus } from '@/hooks/use-status'
import { useSystemConfig } from '@/hooks/use-system-config'
import { DEFAULT_LOGO, DEFAULT_SYSTEM_NAME } from '@/lib/constants'
import { cn } from '@/lib/utils'

export interface FooterLink {
  /** i18n key rendered as the link label */
  text: string
  /** Route path, absolute URL, or `#anchor` for an in-page target */
  href: string
}

export interface FooterColumnProps {
  /** i18n key rendered as the column title */
  title: string
  links: FooterLink[]
}

interface FooterProps {
  logo?: string
  name?: string
  columns?: FooterColumnProps[]
  copyright?: string
  className?: string
}

function FooterLinkItem(props: { link: FooterLink }) {
  const { t } = useTranslation()
  const isExternal = props.link.href.startsWith('http')
  // `#...` or `/#...` targets a section anchor and must not go through router path matching
  const isAnchor =
    props.link.href.startsWith('#') || props.link.href.startsWith('/#')
  const label = t(props.link.text)
  const linkClassName =
    'text-muted-foreground hover:text-foreground text-sm transition-colors duration-200'

  if (isExternal) {
    return (
      <a
        href={props.link.href}
        target='_blank'
        rel='noopener noreferrer'
        className={linkClassName}
      >
        {label}
      </a>
    )
  }

  if (isAnchor) {
    return (
      <a href={props.link.href} className={linkClassName}>
        {label}
      </a>
    )
  }

  return (
    <Link to={props.link.href} className={linkClassName}>
      {label}
    </Link>
  )
}

// Renders User Agreement / Privacy Policy links inline with the parent's
// copyright row when either is configured in System Settings → Site. Emits
// fragmented siblings so the parent flex container's gap controls spacing.
function LegalLinks(props: { leadingSeparator?: boolean }) {
  const { t } = useTranslation()
  const { status } = useStatus()
  const items: { key: string; label: string; href: string }[] = []
  if (status?.user_agreement_enabled) {
    items.push({
      key: 'user-agreement',
      label: t('User Agreement'),
      href: '/user-agreement',
    })
  }
  if (status?.privacy_policy_enabled) {
    items.push({
      key: 'privacy-policy',
      label: t('Privacy Policy'),
      href: '/privacy-policy',
    })
  }
  if (status?.refund_policy_enabled) {
    items.push({
      key: 'refund-policy',
      label: t('Refund Policy'),
      href: '/refund-policy',
    })
  }
  if (items.length === 0) {
    return null
  }
  return (
    <>
      {items.map((item, index) => (
        <Fragment key={item.key}>
          {(props.leadingSeparator || index > 0) && (
            <span aria-hidden='true' className='text-muted-foreground/30'>
              ·
            </span>
          )}
          <Link
            to={item.href}
            className='hover:text-foreground transition-colors duration-200'
          >
            {item.label}
          </Link>
        </Fragment>
      ))}
    </>
  )
}

// Renders optional regulatory filing identifiers (ICP / PSB) when configured.
function RegulatoryFilings(props: { leadingSeparator?: boolean }) {
  const { status } = useStatus()
  const icp = status?.icp_license?.trim() ?? ''
  const psb = status?.psb_license?.trim() ?? ''
  const items: { key: string; label: string; href?: string }[] = []
  if (icp) {
    items.push({ key: 'icp', label: icp, href: 'https://beian.miit.gov.cn/' })
  }
  if (psb) {
    items.push({ key: 'psb', label: psb })
  }

  if (items.length === 0) {
    return null
  }

  return (
    <>
      {items.map((item, index) => (
        <Fragment key={item.key}>
          {(props.leadingSeparator || index > 0) && (
            <span aria-hidden='true' className='text-muted-foreground/30'>
              ·
            </span>
          )}
          {item.href ? (
            <a
              href={item.href}
              target='_blank'
              rel='noopener noreferrer'
              className='hover:text-foreground transition-colors duration-200'
            >
              {item.label}
            </a>
          ) : (
            <span>{item.label}</span>
          )}
        </Fragment>
      ))}
    </>
  )
}

export function Footer(props: FooterProps) {
  const { t } = useTranslation()
  const { status } = useStatus()
  const {
    systemName,
    logo: systemLogo,
    footerHtml,
    demoSiteEnabled,
  } = useSystemConfig()

  const displayLogo = systemLogo || props.logo || DEFAULT_LOGO
  const displayName = systemName || props.name || DEFAULT_SYSTEM_NAME
  const isDemoSiteMode = Boolean(demoSiteEnabled)
  const currentYear = new Date().getFullYear()
  const trimmedFooterHtml = footerHtml?.trim() ?? ''

  const fallbackColumns = useMemo<FooterColumnProps[]>(
    () => [
      {
        title: 'home.footer.product',
        links: [
          { text: 'home.footer.models', href: '/pricing' },
          { text: 'home.footer.plans', href: '/#pricing' },
          { text: 'home.footer.integration', href: '/#integration' },
        ],
      },
      {
        title: 'footer.columns.docs.title',
        links: [
          { text: 'home.footer.guide', href: '/docs' },
          { text: 'home.footer.faq', href: '/#faq' },
          { text: 'home.footer.contact', href: '/about' },
        ],
      },
      {
        title: 'home.footer.about',
        links: [
          { text: 'home.footer.aboutUs', href: '/about' },
          { text: 'User Agreement', href: '/user-agreement' },
          { text: 'Privacy Policy', href: '/privacy-policy' },
          { text: 'Refund Policy', href: '/refund-policy' },
        ],
      },
    ],
    []
  )

  const displayColumns = props.columns ?? fallbackColumns

  if (trimmedFooterHtml) {
    return (
      <footer
        className={cn(
          'border-border/40 relative z-10 border-t',
          props.className
        )}
      >
        <div className='mx-auto w-full max-w-6xl px-6 py-5'>
          <div className='bg-muted/20 border-border/50 flex flex-col items-center justify-between gap-4 rounded-2xl border px-4 py-4 backdrop-blur-sm sm:flex-row sm:px-5'>
            <HtmlContent
              content={trimmedFooterHtml}
              variant='inline'
              className='custom-footer prose-sm text-muted-foreground min-w-0 text-center text-sm sm:text-left'
            />
            <div className='border-border/60 text-muted-foreground/45 flex w-full flex-wrap items-center justify-center gap-x-3 gap-y-1 border-t pt-4 text-xs sm:w-auto sm:justify-end sm:border-t-0 sm:border-l sm:pt-0 sm:pl-5'>
              {status?.license_notice && (
                <span className='max-w-[280px] text-center whitespace-pre-wrap sm:text-right'>
                  {status.license_notice}
                </span>
              )}
              <RegulatoryFilings />
              <LegalLinks />
            </div>
          </div>
        </div>
      </footer>
    )
  }

  return (
    <footer
      className={cn('border-border/40 relative z-10 border-t', props.className)}
    >
      <div className='mx-auto max-w-6xl px-6 py-12 md:py-16'>
        <div className='flex flex-col justify-between gap-10 md:flex-row md:items-start md:gap-16'>
          {/* Brand lockup + tagline & copyright (matches clean reference footer, operator hidden) */}
          <div className='flex flex-col gap-3 sm:flex-row sm:items-start sm:gap-5'>
            <Link to='/' className='group flex shrink-0 items-center gap-2.5'>
              <img
                src={displayLogo}
                alt={displayName}
                className='size-8 rounded-lg object-contain'
              />
              <span className='text-base font-semibold tracking-tight'>
                {displayName}
              </span>
            </Link>
            <div className='space-y-1.5 text-xs leading-relaxed'>
              <p className='text-muted-foreground max-w-sm'>
                {t('footer.brandTagline', { site: displayName })}
              </p>
              <p className='text-muted-foreground/70'>
                &copy; {currentYear} {displayName}.{' '}
                {props.copyright ?? t('footer.defaultCopyright')}
              </p>
              <div className='text-muted-foreground/70 flex flex-wrap items-center gap-x-2 gap-y-1 pt-1'>
                {status?.license_notice && (
                  <span className='whitespace-pre-wrap'>
                    {status.license_notice}
                  </span>
                )}
                <RegulatoryFilings
                  leadingSeparator={Boolean(status?.license_notice)}
                />
                <LegalLinks
                  leadingSeparator={Boolean(
                    status?.license_notice ||
                      status?.icp_license?.trim() ||
                      status?.psb_license?.trim()
                  )}
                />
              </div>
            </div>
          </div>

          {/* Links columns: admin-configured columns always render; the
              default site columns only appear in demo-site mode */}
          {(isDemoSiteMode || props.columns) && (
            <div className='grid grid-cols-3 gap-8 md:gap-16'>
              {displayColumns.map((column) => (
                <div key={column.title}>
                  <p className='text-foreground mb-3 text-xs font-semibold'>
                    {t(column.title)}
                  </p>
                  <ul className='space-y-2.5'>
                    {column.links.map((link) => (
                      <li key={`${link.text}:${link.href}`}>
                        <FooterLinkItem link={link} />
                      </li>
                    ))}
                  </ul>
                </div>
              ))}
            </div>
          )}
        </div>
      </div>
    </footer>
  )
}
