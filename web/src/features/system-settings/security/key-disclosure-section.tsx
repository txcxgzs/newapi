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
import { zodResolver } from '@hookform/resolvers/zod'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import * as z from 'zod'

import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormLabel,
} from '@/components/ui/form'
import { Switch } from '@/components/ui/switch'

import {
  SettingsForm,
  SettingsSwitchContent,
  SettingsSwitchItem,
} from '../components/settings-form-layout'
import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { useResetForm } from '../hooks/use-reset-form'
import { useUpdateOption } from '../hooks/use-update-option'

const keyDisclosureSchema = z.object({
  ChannelKeyVerificationEnabled: z.boolean(),
})

type KeyDisclosureFormValues = z.infer<typeof keyDisclosureSchema>

type KeyDisclosureSectionProps = {
  defaultValues: KeyDisclosureFormValues
}

export function KeyDisclosureSection({
  defaultValues,
}: KeyDisclosureSectionProps) {
  const { t } = useTranslation()
  const updateOption = useUpdateOption()

  const form = useForm<KeyDisclosureFormValues>({
    resolver: zodResolver(keyDisclosureSchema),
    defaultValues,
  })

  useResetForm(form, defaultValues)

  const onSubmit = async (data: KeyDisclosureFormValues) => {
    if (
      data.ChannelKeyVerificationEnabled !==
      defaultValues.ChannelKeyVerificationEnabled
    ) {
      await updateOption.mutateAsync({
        key: 'ChannelKeyVerificationEnabled',
        value: data.ChannelKeyVerificationEnabled,
      })
    }
  }

  return (
    <SettingsSection title={t('Channel Key Security')}>
      <Form {...form}>
        <SettingsForm onSubmit={form.handleSubmit(onSubmit)}>
          <SettingsPageFormActions
            onSave={form.handleSubmit(onSubmit)}
            isSaving={updateOption.isPending}
          />
          <FormField
            control={form.control}
            name='ChannelKeyVerificationEnabled'
            render={({ field }) => (
              <SettingsSwitchItem>
                <SettingsSwitchContent>
                  <FormLabel>
                    {t('Require secondary verification to view channel keys')}
                  </FormLabel>
                  <FormDescription>
                    {t(
                      'When enabled, root administrators must verify via Passkey, 2FA, or password before viewing full channel API keys. Disable to allow direct access while still recording audit logs.'
                    )}
                  </FormDescription>
                </SettingsSwitchContent>
                <FormControl>
                  <Switch
                    checked={field.value}
                    onCheckedChange={field.onChange}
                  />
                </FormControl>
              </SettingsSwitchItem>
            )}
          />
        </SettingsForm>
      </Form>
    </SettingsSection>
  )
}
