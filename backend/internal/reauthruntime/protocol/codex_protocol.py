"""Codex-only protocol login. Tokens leave this process only over its private pipe."""
from __future__ import annotations

import base64
import json
import logging
import os
import re
import secrets
import signal
import sys
import time
from datetime import datetime, timezone
from email.utils import parsedate_to_datetime
from urllib.parse import urlencode, urlsplit

from reauth.http_client import AuthStop, phone_verification_url
from reauth.oauth_client import OAuthClient, OAUTH_CLIENT_ID, OAUTH_ISSUER, OAUTH_REDIRECT_URI
from reauth.chatgpt_client import ChatGPTClient
from reauth.totp import TotpMfaClient
from reauth.utils import generate_pkce

import interstitial_solver

AUTH = 'https://api.openai.com/auth'
PERSONAL = frozenset({'free', 'go', 'plus', 'pro'})
ORGANIZATION = frozenset({'team', 'business', 'self_serve_business_prolite',
    'self_serve_business_usage_based', 'enterprise', 'ent26', 'enterprise_cbp_usage_based',
    'enterprise_cbp_automation', 'edu', 'edu_plus', 'edu_pro'})
PHONE_STEPS = frozenset({'add_phone', 'phone_required', 'phone_number_required', 'phone_verification',
    'phone_verification_required', 'phone_otp_verification', 'sms_verification_required',
    'sms_otp_verification', 'add_phone_requires_sms_client'})
ERRORS = {'oauth_cloudflare_challenge': 'security_check',
    'invalid_username_or_password': 'password_rejected', 'invalid_password': 'password_rejected',
    'rate_limit_exceeded': 'rate_limited', 'mfa_totp_verification_failed': 'totp_rejected',
    'mfa_totp_code_unavailable': 'totp_rejected', 'account_deactivated': 'account_blocked',
    'account_disabled': 'account_blocked', 'email_otp_provider_required': 'additional_verification',
    'mfa_totp_secret_required': 'additional_verification',
    'mfa_totp_factor_not_available': 'additional_verification',
    'mfa_primary_factor_required': 'additional_verification',
    **dict.fromkeys(PHONE_STEPS, 'phone_verification_required')}


PREMIUM = 'self_serve_business_prolite'
KNOWN_PLANS = PERSONAL | ORGANIZATION | {'prolite', 'promax'}


def parse_account_catalog(data):
    accounts = data.get('accounts') if isinstance(data, dict) else None
    if not isinstance(accounts, dict) or len(accounts) > 101:
        return None
    choices = {}
    for key, entry in accounts.items():
        account = entry.get('account') if isinstance(entry, dict) else None
        if not isinstance(account, dict):
            return None
        wid = account.get('account_id') or key
        if wid == 'default' or not isinstance(wid, str) or not re.fullmatch(r'[A-Za-z0-9_-]{1,128}', wid):
            return None
        entitlement = entry.get('entitlement') or {}
        if not isinstance(entitlement, dict):
            return None
        plan = account.get('plan_type') or entitlement.get('subscription_plan')
        plan = plan if isinstance(plan, str) and plan in KNOWN_PLANS else 'unknown'
        for obj in (account, entry):
            if (any(obj.get(flag) is True for flag in ('disabled', 'is_disabled', 'deactivated', 'is_deactivated'))
                    or any(obj.get(field) for field in ('disabled_at', 'deactivated_at', 'deleted_at'))
                    or any(obj.get(field) in ('disabled', 'deactivated', 'deleted', 'inactive', 'suspended')
                           for field in ('status', 'state'))):
                plan = None
        expiry = entitlement.get('expires_at')
        if expiry:
            try:
                if datetime.fromisoformat(expiry.replace('Z', '+00:00')) <= datetime.now(timezone.utc):
                    plan = None
            except (AttributeError, TypeError, ValueError):
                return None
        if wid in choices and choices[wid] != plan:
            return None
        choices[wid] = plan
    return choices if len(choices) <= 100 else None


def workspace_choices(data):
    rows = data.get('workspaces') if isinstance(data, dict) else None
    if not isinstance(rows, list) or not 0 < len(rows) <= 100:
        raise AuthStop('workspace_unavailable')
    choices = {}
    for row in rows:
        wid = row.get('id') if isinstance(row, dict) else None
        if not isinstance(wid, str) or not re.fullmatch(r'[a-zA-Z0-9_-]{1,128}', wid) or wid in choices:
            raise AuthStop('workspace_unavailable')
        plan = row.get('plan_type') or row.get('chatgpt_plan_type')
        choices[wid] = plan if isinstance(plan, str) and plan in KNOWN_PLANS else 'unknown'
    return choices


def choose_workspace(data, expected='', preferred=''):
    choices = workspace_choices(data)
    if expected or preferred:
        selected = expected or preferred
        if selected not in choices:
            raise AuthStop('workspace_unavailable')
        reason = 'original' if expected else 'specified'
    else:
        matches = [wid for wid, plan in choices.items() if plan == PREMIUM]
        if len(matches) > 1:
            raise AuthStop('workspace_selection_required')
        if 'unknown' in choices.values():
            raise AuthStop('workspace_plan_pending')
        if matches:
            selected, reason = matches[0], 'unique_premium'
        else:
            free = [wid for wid, plan in choices.items() if plan == 'free']
            if len(free) > 1:
                raise AuthStop('workspace_selection_required')
            if not free:
                raise AuthStop('workspace_premium_unavailable')
            selected, reason = free[0], 'unique_free'
    return {'workspace': selected, 'plan': choices[selected], 'reason': reason}


class WorkspaceOAuthClient(OAuthClient):
    def __init__(self, config, *, claim, **kwargs):
        super().__init__(config, **kwargs)
        self.claim, self.selection = claim, None

    def _extract_workspace_id_from_session(self):
        # Both an administrator's target and a previously verified selection
        # survive a direct callback or a second consent screen with no cookie.
        if self.selection:
            return self.selection['workspace']
        target = self.claim.get('expected_workspace') or self.claim.get('preferred_workspace_id')
        if target:
            data = self._decode_oauth_session_cookie()
            rows = data.get('workspaces') if isinstance(data, dict) else None
            if isinstance(rows, list) and rows and not any(isinstance(row, dict) and row.get('id') == target for row in rows):
                catalog = self.account_catalog(None)
                if catalog is not None and not catalog.get(target):
                    raise AuthStop('workspace_unavailable')
            return target
        return self.discover_workspace()

    def discover_workspace(self, grant=None):
        data = self._decode_oauth_session_cookie()
        try:
            choices = workspace_choices(data)
        except AuthStop as exc:
            if exc.code != 'workspace_unavailable':
                raise
            data = None
            choices = {}
        if not choices or 'unknown' in choices.values() or PREMIUM not in choices.values() or (
                grant and grant['chatgpt_account_id'] not in choices):
            catalog = self.account_catalog(grant)
            # A sole personal picker entry may precede the authenticated
            # catalog. Re-run discovery with the grant before committing it.
            if not grant and catalog is None and len(choices) == 1:
                wid, plan = next(iter(choices.items()))
                if plan == 'free' or (plan == 'unknown' and data['workspaces'][0].get('kind') == 'personal'):
                    return wid
            if catalog is None and (not choices or (grant and grant['chatgpt_account_id'] not in choices)
                    or (PREMIUM not in choices.values() and 'unknown' not in choices.values())):
                raise AuthStop('workspace_plan_pending')
            if catalog is not None:
                # Keep unresolved cookie-only IDs. An omitted team could be a
                # second Premium. An explicitly inactive entry is ineligible.
                for wid in choices.keys() - catalog.keys():
                    choices[wid] = 'unknown'
                for wid, plan in catalog.items():
                    if plan is None:
                        choices.pop(wid, None)
                    elif plan != 'unknown' or wid not in choices:
                        choices[wid] = plan
            if grant and choices.get(grant['chatgpt_account_id']) == 'unknown':
                choices[grant['chatgpt_account_id']] = grant['plan_type']
            if grant and grant['plan_type'] == PREMIUM and grant['chatgpt_account_id'] not in choices:
                raise AuthStop('workspace_plan_pending')
            if not choices:
                raise AuthStop('workspace_premium_unavailable')
        if len(choices) > 100:
            raise AuthStop('workspace_plan_pending')
        rows = [{'id': wid, 'plan_type': plan} for wid, plan in choices.items()]
        try:
            self.selection = choose_workspace({'workspaces': rows})
        except AuthStop as exc:
            # A picker may expose a single organization alongside personal
            # spaces but no plans. Continue to token exchange for evidence.
            # This is not a selection that can be committed.
            if exc.code == 'workspace_plan_pending' and not grant and isinstance(data, dict):
                candidates = data.get('workspaces') or []
                if all(isinstance(row, dict) and row.get('kind') in ('organization', 'team', 'business', 'personal')
                       for row in candidates) and {row.get('id') for row in candidates} == set(choices):
                    teams = [row['id'] for row in candidates if row['kind'] != 'personal']
                    if len(teams) == 1:
                        return teams[0]
            raise
        finally:
            self.report_choices(rows, self.selection)
        return self.selection['workspace']

    def account_catalog(self, grant):
        # All requests use the existing same-user session and fixed HTTPS
        # destinations. Never follow a redirect with the bearer.
        def fetch(bearer):
            response = self.session.get('https://chatgpt.com/backend-api/accounts/check/v4-2023-04-27',
                headers={'Authorization': 'Bearer ' + bearer}, timeout=8, allow_redirects=False)
            if response.status_code == 200:
                return parse_account_catalog(response.json())
            return None

        try:
            if grant:
                result = fetch(grant['access_token'])
                if result is not None:
                    return result
            response = self.session.get('https://chatgpt.com/api/auth/session', timeout=8, allow_redirects=False)
            if response.status_code == 200:
                session = response.json()
                email = session.get('user', {}).get('email')
                bearer = session.get('accessToken')
                if isinstance(email, str) and email.casefold() == self.claim['login_email'].casefold():
                    if isinstance(bearer, str) and bearer:
                        return fetch(bearer)
        except (AttributeError, TypeError, ValueError, OSError, RuntimeError):
            pass
        return None

    def _extract_workspace_id_from_html(self, _html):
        # A bare ID extracted from HTML does not prove a workspace's type.
        raise AuthStop('workspace_selection_required')

    def _select_organization_for_callback(self, data, *args):
        root = data.get('data') if isinstance(data, dict) and isinstance(data.get('data'), dict) else data
        orgs = (root.get('orgs') or root.get('organizations') or []) if isinstance(root, dict) else []
        if orgs and (not isinstance(orgs, list) or len(orgs) != 1 or not isinstance(orgs[0], dict)):
            raise AuthStop('workspace_selection_required')
        if orgs and len(orgs[0].get('projects') or []) > 1:
            raise AuthStop('workspace_selection_required')
        return super()._select_organization_for_callback(data, *args)


def decode_token(raw):
    try:
        if not isinstance(raw, str) or len(raw) > 32768 or len(raw.split('.')) != 3:
            raise ValueError()
        body = raw.split('.')[1]
        claims = json.loads(base64.urlsafe_b64decode(body + '=' * (-len(body) % 4)))
        if not isinstance(claims, dict) or not isinstance(claims.get('exp'), (int, float)) or claims['exp'] <= time.time():
            raise ValueError()
        return claims
    except Exception:
        raise AuthStop('identity_mismatch') from None


def token_credentials(tokens, claim, report_final=None):
    if not isinstance(tokens, dict) or not isinstance(tokens.get('refresh_token'), str) or not tokens['refresh_token']:
        raise AuthStop('identity_mismatch')
    access, identity = decode_token(tokens.get('access_token')), decode_token(tokens.get('id_token'))
    a, i = access.get(AUTH, {}), identity.get(AUTH, {})
    if not isinstance(a, dict) or not isinstance(i, dict):
        raise AuthStop('identity_mismatch')
    workspace, user = a.get('chatgpt_account_id'), a.get('chatgpt_user_id') or a.get('user_id')
    email = str(identity.get('email') or '').lower()
    audience = identity.get('aud')
    audience = [audience] if isinstance(audience, str) else audience if isinstance(audience, list) else []
    access_plan, id_plan = a.get('chatgpt_plan_type'), i.get('chatgpt_plan_type')
    if (report_final and email == str(claim.get('login_email', '')).lower()
            and isinstance(workspace, str) and re.fullmatch(r'[A-Za-z0-9_-]{1,128}', workspace)):
        observed = access_plan or id_plan
        if not isinstance(observed, str) or observed not in KNOWN_PLANS or (access_plan and id_plan and access_plan != id_plan):
            observed = 'unknown'
        report_final(workspace, observed)
    if access_plan and id_plan and access_plan != id_plan:
        raise AuthStop('identity_mismatch')
    plan = access_plan or id_plan
    if ((access.get('client_id') or access.get('azp')) != OAUTH_CLIENT_ID or OAUTH_CLIENT_ID not in audience
            or not isinstance(workspace, str) or not re.fullmatch(r'[A-Za-z0-9_-]{1,128}', workspace)
            or not isinstance(user, str) or not user or email != str(claim.get('login_email', '')).lower()
            or (access.get('email') and str(access['email']).lower() != email)
            or (i.get('chatgpt_account_id') and i['chatgpt_account_id'] != workspace)
            or ((i.get('chatgpt_user_id') or i.get('user_id')) and (i.get('chatgpt_user_id') or i.get('user_id')) != user)):
        raise AuthStop('identity_mismatch')
    if not isinstance(plan, str) or plan not in KNOWN_PLANS:
        raise AuthStop('workspace_plan_pending')
    credentials = {key: tokens[key] for key in ('access_token', 'refresh_token', 'id_token')}
    credentials.update(client_id=OAUTH_CLIENT_ID, email=identity['email'], chatgpt_account_id=workspace,
        chatgpt_user_id=user, expires_at=access['exp'], plan_type=plan)
    return credentials


def validate_workspace(grant, claim, selection=None):
    selection = selection or {}
    target = claim.get('expected_workspace') or claim.get('preferred_workspace_id')
    workspace, plan = grant['chatgpt_account_id'], grant['plan_type']
    if ((target and target != workspace) or (selection.get('workspace') and selection['workspace'] != workspace)
            or selection.get('plan') not in (None, 'unknown', plan)):
        raise AuthStop('identity_mismatch')
    if not target and (selection.get('reason'), plan) not in (('unique_premium', PREMIUM), ('unique_free', 'free')):
        raise AuthStop('workspace_selection_required')
    return grant


def retry_after_seconds(raw):
    if not raw or len(raw) > 64:
        return 'none'
    if re.fullmatch(r'[0-9]+', raw):
        return str(min(86400, int(raw)))
    try:
        date = parsedate_to_datetime(raw)
        if date.tzinfo is not None:
            return str(max(0, min(86400, int(date.timestamp() - time.time()))))
    except (TypeError, ValueError, OverflowError, OSError):
        pass
    return 'none'


def response_evidence(headers, marker):
    mitigated = headers.get('cf-mitigated', '')
    header = mitigated == 'challenge'
    signal = ('both' if marker else 'header') if header else ('body' if marker else 'none')
    server = headers.get('server', '').lower()
    ray = headers.get('cf-ray', '')
    if not re.fullmatch(r'[0-9a-fA-F]{16}(?:-[A-Z]{3})?', ray):
        ray = 'none'
    mime = headers.get('content-type', '').partition(';')[0].strip().lower()
    content = {'text/html': 'html', 'application/json': 'json'}.get(mime, 'other' if mime else 'none')
    retry = retry_after_seconds(headers.get('retry-after', '').strip())
    return (f"cf_mitigated={'challenge' if header else 'other' if mitigated else 'none'} "
            f"challenge_signal={signal} body_marker={marker or 'none'} "
            f"server={'cloudflare' if server == 'cloudflare' else 'other' if server else 'none'} "
            f"cf_ray={ray} retry_after={retry} content_type={content}")


class Progress:
    def __init__(self, emit):
        self.emit, self.started = emit, time.monotonic()
        self.stage, self.action = 'protocol_connecting', 'open_login'
        self.action_started, self.status, self.response = self.started, 0, 'none'
        self.evidence = None

    def observe(self, method, url, response=None):
        path = urlsplit(str(url)).path
        operations = {'/api/accounts/authorize/continue': ('email_submitted', 'submit_email'),
            '/api/accounts/password/verify': ('password_submitted', 'submit_password'),
            '/api/accounts/mfa/verify': ('mfa_submitted', 'submit_mfa'),
            '/api/accounts/workspace/select': ('waiting_callback', 'select_workspace'),
            '/api/accounts/organization/select': ('waiting_callback', 'select_workspace'),
            '/oauth/token': ('exchanging_token', 'exchange_token')}
        stage, action = operations.get(path, (self.stage, 'read_page'))
        if response is None:
            self.evidence = None
            self.action, self.action_started = action, time.monotonic()
            self.status, self.response = 0, 'none'
            return
        self.status = response.status_code
        self.response = 'token' if path == '/oauth/token' else 'auth_request' if path.startswith('/api/') else 'document'
        header_challenge = response.headers.get('cf-mitigated') == 'challenge'
        marker = OAuthClient._cloudflare_challenge_marker(response)
        if self.status == 403 or header_challenge:
            self.evidence = response_evidence(response.headers, marker)
        if header_challenge or marker:
            raise AuthStop('security_check')
        if self.status == 403:
            # This response may be handled by the client before the task completes.
            self.emit('forbidden', evidence=self.evidence)
        if self.status == 429:
            raise AuthStop('rate_limited')
        if self.status >= 500:
            raise AuthStop('service_error')
        try:
            data = response.json()
        except Exception:
            data = {}
        if phone_verification_url(response.headers.get('location')):
            raise AuthStop('phone_verification_required')
        if isinstance(data, dict):
            error = data.get('error')
            message = error.get('message') if isinstance(error, dict) else None
            error = error.get('code', '') if isinstance(error, dict) else error
            page = data.get('page')
            page = page.get('type', '') if isinstance(page, dict) else ''
            if ((isinstance(page, str) and page in PHONE_STEPS) or phone_verification_url(data.get('continue_url'))
                    or message in ('You must provide a phone number to continue.', 'Phone verification required.')):
                raise AuthStop('phone_verification_required')
            if isinstance(error, str) and error in ERRORS:
                raise AuthStop(ERRORS[error])
            if page == 'email_otp_verification':
                raise AuthStop('additional_verification')
        if self.status < 400 and path in operations:
            self.stage = stage
            self.emit('stage', stage=stage)

    def diagnostic(self):
        now = time.monotonic()
        data = dict(stage=self.stage, action=self.action, elapsed_ms=min(360000, int((now-self.started)*1000)),
            action_ms=min(360000, int((now-self.action_started)*1000)), http_status=self.status, response=self.response)
        if self.evidence is not None:
            data['evidence'] = self.evidence
        return data


def exchange_workspace_grant(oauth, chat, claim, target, progress):
    verifier, challenge = generate_pkce()
    state = secrets.token_urlsafe(32)
    params = {'response_type': 'code', 'client_id': OAUTH_CLIENT_ID, 'redirect_uri': OAUTH_REDIRECT_URI,
        'scope': 'openid profile email offline_access', 'code_challenge': challenge,
        'code_challenge_method': 'S256', 'state': state}
    if target:
        params['allowed_workspace_id'] = target
    progress.emit('stage', stage='protocol_connecting')
    result = oauth.authorize_external_oauth_url(OAUTH_ISSUER + '/oauth/authorize?' + urlencode(params), chat,
        expected_state=state, user_agent=chat.ua, impersonate=chat.impersonate,
        email=claim['login_email'], password=claim['password'], mfa_client=TotpMfaClient(claim.get('totp_secret', '')))
    if not isinstance(result, dict) or not result.get('ok'):
        raise AuthStop(ERRORS.get(str((result or {}).get('error', '')), 'verification_failed'))
    if not result.get('callback_url_validated') or not result.get('code') or result.get('state') != state:
        raise AuthStop('identity_mismatch')
    tokens = oauth._exchange_code_for_tokens(result['code'], verifier, chat.ua, chat.impersonate)
    return token_credentials(tokens, claim, lambda wid, plan: progress.emit('workspace_result', final=wid, plan=plan))


def authorize_workspace(oauth, chat, claim, progress):
    expected = claim.get('expected_workspace')
    target = expected or claim.get('preferred_workspace_id')
    grant = exchange_workspace_grant(oauth, chat, claim, target, progress)
    if not target:
        target = oauth.selection['workspace'] if oauth.selection else oauth.discover_workspace(grant)
    if target != grant['chatgpt_account_id']:
        # The first grant is evidence, never the credential to persist. Use a
        # fresh authorization code, state and PKCE verifier for the chosen team.
        user = grant['chatgpt_user_id']
        grant = exchange_workspace_grant(oauth, chat, claim, target, progress)
        if user != grant['chatgpt_user_id']:
            raise AuthStop('identity_mismatch')
        if target != grant['chatgpt_account_id']:
            raise AuthStop('workspace_unavailable')
    validate_workspace(grant, claim, oauth.selection)
    if not oauth.selection:
        # Explicit or original target confirmed by the direct grant itself.
        row = {'id': target, 'plan_type': grant['plan_type']}
        selected = choose_workspace({'workspaces': [row]}, expected, claim.get('preferred_workspace_id'))
        oauth.report_choices([row], selected)
    return grant


def solve_clearance(claim, chat):
    """Obtain a Cloudflare clearance for an account that just hit a challenge.

    Called only after a security_check stop, so a solve is never paid for a task
    that would have gone through. The solved cookies and agent are pinned onto
    the session that already made the attempt, which keeps the egress address,
    the user agent and the clearance consistent with the browser that produced
    them. Any failure returns False and the caller re-raises the original stop.
    """
    try:
        solution = interstitial_solver.solve(claim, chat.ua)
    except Exception:
        return False
    if solution is None or not interstitial_solver.apply(chat.session, solution):
        return False
    # Every request in the vendored client sets User-Agent from this value, so
    # the solved agent has to replace it too or the clearance stops matching
    # the requests it was issued for.
    chat.ua = solution['useragent']
    return True


def authorize(claim, progress):
    if not isinstance(claim, dict) or not claim.get('login_email') or not claim.get('password'):
        raise AuthStop('worker_failed')
    chat, oauth = None, None
    try:
        chat = ChatGPTClient(proxy=claim.get('proxy_url', ''), verbose=False, impersonate='chrome133a')
        chat.current_email = claim['login_email']
        oauth = WorkspaceOAuthClient({'oauth_phone_strategy': 'sms', 'sub2api_oauth_max_hops': 20,
            'sub2api_oauth_impersonates': 'chrome133a', 'sub2api_redirect_uri': OAUTH_REDIRECT_URI},
            claim=claim, proxy=claim.get('proxy_url', ''), verbose=False)
        oauth.report_choices = lambda choices, selection: progress.emit('workspaces', choices=choices,
            selected=(selection or {}).get('workspace', ''), reason=(selection or {}).get('reason', ''))
        oauth.session.close()
        oauth.session = chat.session
        chat.session.observer = progress.observe
        try:
            return authorize_workspace(oauth, chat, claim, progress)
        except AuthStop as stop:
            # A challenge is raised before any credential is submitted, so the
            # same session can be replayed once with a solved clearance; every
            # grant in the workspace flow carries its own state and verifier.
            # Any other stop means the stored login is wrong and is not retried.
            if stop.code != 'security_check' or not solve_clearance(claim, chat):
                raise
            return authorize_workspace(oauth, chat, claim, progress)
    finally:
        if chat is not None:
            chat.session.close()


def main():
    output = sys.stdout
    # Even vendored verbose/exception output must not reach worker logs.
    sys.stdout = open(os.devnull, 'w')
    sys.stderr = open(os.devnull, 'w')
    logging.disable(logging.CRITICAL)
    def emit(kind, **data):
        output.write(json.dumps({'type': kind, **data}, separators=(',', ':')) + '\n')
        output.flush()
    progress = Progress(emit)
    claim = {}
    try:
        if hasattr(signal, 'SIGALRM'):
            def timeout(*_args):
                raise AuthStop('timeout')
            signal.signal(signal.SIGALRM, timeout)
            signal.alarm(180)
        raw = sys.stdin.buffer.read(32769)
        if len(raw) > 32768:
            raise AuthStop('worker_failed')
        claim = json.loads(raw)
        credentials = authorize(claim, progress)
        emit('result', credentials=credentials)
        credentials.clear()
    except AuthStop as exc:
        emit('error', code=exc.code, diagnostic=progress.diagnostic())
    except Exception:
        emit('error', code='transport_error', diagnostic=progress.diagnostic())
    finally:
        if hasattr(signal, 'SIGALRM'):
            signal.alarm(0)
        if isinstance(claim, dict):
            claim.clear()


if __name__ == '__main__':
    main()
