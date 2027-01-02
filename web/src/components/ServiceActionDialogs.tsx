// Service action dialogs shared by the inference service list and detail
// pages: autoscaling policy, scale, delete, stop and start. They live here so
// both pages offer exactly the same actions and copy (the detail page used to
// have no actions at all).
//
// Every dialog receives the service it acts on and reports through a callback;
// the caller owns the state, the notice and the reload.

import { useState } from 'react';
import {
  api,
  ApiError,
  type AutoscalingPolicy,
  type InferenceServiceSummary,
} from '../api';
import { Dialog, ErrorBanner } from '../components';
import { FieldLabel, FormLegend, RequiredStatus } from './FormField';
import { useI18n } from '../i18n';

// AutoscalingDialog edits a service's per-service autoscaling policy
// (feature #16, FR2.2-FR2.5).
export function AutoscalingDialog({
  service,
  orgId,
  onClose,
  onSaved,
}: {
  service: InferenceServiceSummary;
  orgId: string;
  onClose: () => void;
  onSaved: () => void;
}) {
  const { t } = useI18n();
  const [policy, setPolicy] = useState<AutoscalingPolicy>({
    enabled: service.autoscalingEnabled ?? false,
    minReplicas: service.minReplicas ?? 1,
    maxReplicas: service.maxReplicas ?? 10,
    targetConcurrency: 32,
    scaleToZero: false,
    cooldownSeconds: 300,
    prefillEnabled: service.prefillEnabled ?? false,
  });
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState('');
  const [fieldErrors, setFieldErrors] = useState<Record<string, string>>({});

  const set = (patch: Partial<AutoscalingPolicy>) => {
    setPolicy((p) => ({ ...p, ...patch }));
    setFieldErrors({});
  };

  const validate = (
    p: AutoscalingPolicy,
    t: (key: string, vars?: Record<string, string | number>) => string,
  ): Record<string, string> => {
    const errs: Record<string, string> = {};
    if (p.minReplicas > p.maxReplicas) errs.maxReplicas = t('services.validationMax');
    if (p.minReplicas === 0 && !p.scaleToZero) errs.minReplicas = t('services.validationMinZero');
    if (p.scaleToZero && p.minReplicas !== 0) errs.scaleToZero = t('services.validationSetMinZero');
    if (p.targetConcurrency < 1 || p.targetConcurrency > 1000) errs.targetConcurrency = t('services.validationConcurrency');
    if (p.cooldownSeconds < 0 || p.cooldownSeconds > 3600) errs.cooldownSeconds = t('services.validationCooldown');
    if (p.maxReplicas < 1 || p.maxReplicas > 100) errs.maxReplicas = t('services.validationMax');
    return errs;
  };

  const submit = async () => {
    const errs = validate(policy, t);
    setFieldErrors(errs);
    if (Object.keys(errs).length > 0) return;
    setSubmitting(true);
    setError('');
    try {
      await api.post(
        `/api/v1/admin/inference-services/${service.serviceId}:autoscaling`,
        orgId,
        { policy },
      );
      onSaved();
    } catch (e) {
      setError(e instanceof ApiError ? `${e.message} (code ${e.code})` : t('services.asUpdateFailed'));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Dialog title={t('services.asTitle', { name: service.name })} onClose={onClose} testId="autoscaling-dialog">
      {!policy.enabled && (
        <div className="warning-banner" data-testid="autoscaling-disable-warning">
          {t('services.asWarning')}
        </div>
      )}
      <FormLegend testId="service-autoscaling-legend" />
      <div className="form-grid">
        <div className="form-field">
          <FieldLabel
            htmlFor="asd-enabled"
            text={t('services.fieldEnabled')}
            requirement="defaulted"
            flag={t('form.reqDefaultValue', {
              value: policy.enabled ? t('common.enabled') : t('common.disabled'),
            })}
          />
          <input
            id="asd-enabled"
            data-testid="asd-enabled"
            type="checkbox"
            checked={policy.enabled}
            onChange={(e) => set({ enabled: e.target.checked })}
          />
        </div>
        <div className="form-field">
          <FieldLabel
            htmlFor="asd-min"
            text={t('services.fieldMinReplicas')}
            requirement="defaulted"
            flag={t('form.reqDefaultValue', { value: String(policy.minReplicas) })}
          />
          <input
            id="asd-min"
            data-testid="asd-min"
            type="number"
            min={0}
            max={100}
            disabled={!policy.enabled}
            value={policy.minReplicas}
            onChange={(e) => set({ minReplicas: parseInt(e.target.value, 10) || 0 })}
          />
          {fieldErrors.minReplicas && <div className="field-error">{fieldErrors.minReplicas}</div>}
        </div>
        <div className="form-field">
          <FieldLabel
            htmlFor="asd-max"
            text={t('services.fieldMaxReplicas')}
            requirement="defaulted"
            flag={t('form.reqDefaultValue', { value: String(policy.maxReplicas) })}
          />
          <input
            id="asd-max"
            data-testid="asd-max"
            type="number"
            min={1}
            max={100}
            disabled={!policy.enabled}
            value={policy.maxReplicas}
            onChange={(e) => set({ maxReplicas: parseInt(e.target.value, 10) || 0 })}
          />
          {fieldErrors.maxReplicas && <div className="field-error">{fieldErrors.maxReplicas}</div>}
        </div>
        <div className="form-field">
          <FieldLabel
            htmlFor="asd-target"
            text={t('services.fieldTargetConcurrency')}
            requirement="defaulted"
            flag={t('form.reqDefaultValue', { value: String(policy.targetConcurrency) })}
          />
          <input
            id="asd-target"
            data-testid="asd-target"
            type="number"
            min={1}
            max={1000}
            disabled={!policy.enabled}
            value={policy.targetConcurrency}
            onChange={(e) => set({ targetConcurrency: parseInt(e.target.value, 10) || 0 })}
          />
          {fieldErrors.targetConcurrency && <div className="field-error">{fieldErrors.targetConcurrency}</div>}
        </div>
        {service.prefillAutoscalingSupported && (
          <div className="form-field">
            <label htmlFor="asd-prefill-enabled">{t('services.fieldPrefillAutoscaling')}</label>
            <input id="asd-prefill-enabled" data-testid="asd-prefill-enabled" type="checkbox"
              disabled={!policy.enabled} checked={policy.prefillEnabled ?? false}
              onChange={(e) => set({ prefillEnabled: e.target.checked })} />
            <div className="field-hint">{t('services.prefillAutoscalingHint')}</div>
          </div>
        )}
        <div className="form-field">
          <label htmlFor="asd-scale-to-zero">{t('services.fieldScaleToZero')}</label>
          <input
            id="asd-scale-to-zero"
            data-testid="asd-scale-to-zero"
            type="checkbox"
            disabled={!policy.enabled || policy.minReplicas !== 0}
            checked={policy.scaleToZero}
            onChange={(e) => set({ scaleToZero: e.target.checked })}
          />
          {fieldErrors.scaleToZero && <div className="field-error">{fieldErrors.scaleToZero}</div>}
        </div>
        <div className="form-field">
          <label htmlFor="asd-cooldown">{t('services.fieldCooldown')}</label>
          <input
            id="asd-cooldown"
            data-testid="asd-cooldown"
            type="number"
            min={0}
            max={3600}
            disabled={!policy.enabled}
            value={policy.cooldownSeconds}
            onChange={(e) => set({ cooldownSeconds: parseInt(e.target.value, 10) || 0 })}
          />
          {fieldErrors.cooldownSeconds && <div className="field-error">{fieldErrors.cooldownSeconds}</div>}
        </div>
      </div>
      {error && <ErrorBanner message={error} />}
      <div className="dialog-actions">
        <button className="secondary" onClick={onClose}>
          {t('common.cancel')}
        </button>
        <button data-testid="submit-autoscaling" disabled={submitting} onClick={() => void submit()}>
          {submitting ? t('common.saving') : t('common.save')}
        </button>
      </div>
    </Dialog>
  );
}

export function ScaleDialog({
  service,
  orgId,
  onClose,
  onScaled,
}: {
  service: InferenceServiceSummary;
  orgId: string;
  onClose: () => void;
  onScaled: () => void;
}) {
  const { t } = useI18n();
  const [replicas, setReplicas] = useState(String(service.replicas));
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState('');

  const submit = async () => {
    const r = parseInt(replicas, 10);
    if (!Number.isInteger(r) || r < 1 || r > 100) {
      setError(t('services.validationReplicas'));
      return;
    }
    setSubmitting(true);
    setError('');
    try {
      await api.post(
        `/api/v1/admin/inference-services/${service.serviceId}:scale`,
        orgId,
        { replicas: String(r) },
      );
      onScaled();
    } catch (e) {
      setError(e instanceof ApiError ? `${e.message} (code ${e.code})` : t('services.scaleFailed'));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Dialog title={t('services.scaleTitle', { name: service.name })} onClose={onClose} testId="scale-dialog">
      <p
        dangerouslySetInnerHTML={{
          __html: t('services.scaleBody', { n: service.replicas }),
        }}
      />
      <div className="form-grid">
        <div className="form-field">
          <FieldLabel
            htmlFor="scale-replicas"
            text={t('services.fieldNewReplicas')}
            requirement="required"
            flag={t('form.reqDefaultValue', { value: replicas })}
          />
          <input
            id="scale-replicas"
            data-testid="scale-replicas-input"
            type="number"
            min={1}
            max={100}
            value={replicas}
            onChange={(e) => setReplicas(e.target.value)}
          />
        </div>
      </div>
      {error && <ErrorBanner message={error} />}
      <div className="dialog-actions">
        <RequiredStatus missing={parseInt(replicas, 10) >= 1 ? [] : [t('services.fieldNewReplicas')]} />
        <button className="secondary" onClick={onClose}>
          {t('common.cancel')}
        </button>
        <button
          data-testid="submit-scale"
          disabled={submitting}
          onClick={() => void submit()}
        >
          {submitting ? t('common.working') : t('services.scale')}
        </button>
      </div>
    </Dialog>
  );
}

export function DeleteDialog({
  service,
  orgId,
  onClose,
  onDeleted,
}: {
  service: InferenceServiceSummary;
  orgId: string;
  onClose: () => void;
  onDeleted: () => void;
}) {
  const { t } = useI18n();
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState('');

  const del = async () => {
    setSubmitting(true);
    setError('');
    try {
      await api.del(`/api/v1/admin/inference-services/${service.serviceId}`, orgId);
      onDeleted();
    } catch (e) {
      setError(e instanceof ApiError ? `${e.message} (code ${e.code})` : t('services.deleteFailed'));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Dialog title={t('services.deleteTitle', { name: service.name })} onClose={onClose} testId="delete-dialog">
      <p>
        {t('services.deleteBody')}
      </p>
      {error && <ErrorBanner message={error} />}
      <div className="dialog-actions">
        <button className="secondary" onClick={onClose}>
          {t('common.cancel')}
        </button>
        <button
          className="danger"
          data-testid="confirm-delete"
          disabled={submitting}
          onClick={() => void del()}
        >
          {submitting ? t('common.deleting') : t('common.delete')}
        </button>
      </div>
    </Dialog>
  );
}

export function StopDialog({
  service,
  orgId,
  onClose,
  onStopped,
}: {
  service: InferenceServiceSummary;
  orgId: string;
  onClose: () => void;
  onStopped: () => void;
}) {
  const { t } = useI18n();
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState('');

  const stop = async () => {
    setSubmitting(true);
    setError('');
    try {
      await api.post(`/api/v1/admin/inference-services/${service.serviceId}:stop`, orgId, {});
      onStopped();
    } catch (e) {
      setError(e instanceof ApiError ? `${e.message} (code ${e.code})` : t('services.stopFailed'));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Dialog title={t('services.stopTitle', { name: service.name })} onClose={onClose} testId="stop-dialog">
      <p>{t('services.stopBody')}</p>
      {error && <ErrorBanner message={error} />}
      <div className="dialog-actions">
        <button className="secondary" onClick={onClose}>
          {t('common.cancel')}
        </button>
        <button data-testid="confirm-stop" disabled={submitting} onClick={() => void stop()}>
          {submitting ? t('services.stopping') : t('services.stop')}
        </button>
      </div>
    </Dialog>
  );
}

export function StartDialog({
  service,
  orgId,
  onClose,
  onStarted,
}: {
  service: InferenceServiceSummary;
  orgId: string;
  onClose: () => void;
  onStarted: () => void;
}) {
  const { t } = useI18n();
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState('');

  const start = async () => {
    setSubmitting(true);
    setError('');
    try {
      await api.post(`/api/v1/admin/inference-services/${service.serviceId}:start`, orgId, {});
      onStarted();
    } catch (e) {
      setError(e instanceof ApiError ? `${e.message} (code ${e.code})` : t('services.startFailed'));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Dialog title={t('services.startTitle', { name: service.name })} onClose={onClose} testId="start-dialog">
      <p>{t('services.startBody')}</p>
      {error && <ErrorBanner message={error} />}
      <div className="dialog-actions">
        <button className="secondary" onClick={onClose}>
          {t('common.cancel')}
        </button>
        <button data-testid="confirm-start" disabled={submitting} onClick={() => void start()}>
          {submitting ? t('services.starting') : t('services.start')}
        </button>
      </div>
    </Dialog>
  );
}
