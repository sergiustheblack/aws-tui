"""Fake AWS endpoint for manually driving aws-tui without touching real AWS.

Route 53 has one hosted zone (example.com, Z1) whose records are kept in
memory, so they can be listed, created, edited and deleted. EC2 has two
instances, two volumes and a key pair, also in memory, so instances can be
started, stopped and terminated, volumes attached, detached and deleted, and
key pairs created, imported and deleted. IAM has users alice (console access,
an access key, an MFA device, policies and a group) and bob (nothing), whose
console password can be set and who can be deleted. Every other request
gets a DescribeInstancesResponse, so other views get an error or an empty list.
Usage: python3 -I hack/fake_aws.py [port]   (default 18555)
"""
import sys
import re
import http.server
import urllib.parse
import xml.etree.ElementTree as ET
from xml.sax.saxutils import escape
EC2NS='http://ec2.amazonaws.com/doc/2016-11-15/'
# instance id -> state, kept in memory so start/stop/terminate can be tried
INSTANCES={
    'i-0aaa': {'name':'web-1','type':'t3.micro','state':'running','ip':'1.2.3.4','az':'us-east-1a','volumes':[('/dev/xvda','vol-0root',True)]},
    'i-0bbb': {'name':'db-1','type':'t3.large','state':'stopped','ip':None,'az':'us-east-1a','volumes':[]},
}
# volume id -> {'name', 'az', 'size', 'state', 'attached': [(instance id, device)]}
VOLUMES={
    'vol-0root': {'name':'web-1-root','az':'us-east-1a','size':8,'state':'in-use','attached':[('i-0aaa','/dev/xvda')]},
    'vol-0data': {'name':'data','az':'us-east-1a','size':100,'state':'available','attached':[]},
}
# key pair id -> {'name', 'type'}
KEYPAIRS={
    'key-0aaa': {'name':'deploy','type':'ed25519'},
}
FAKE_PRIVATE_KEY='-----BEGIN OPENSSH PRIVATE KEY-----\nfake\n-----END OPENSSH PRIVATE KEY-----\n'
STATE_CODES={'pending':0,'running':16,'shutting-down':32,'terminated':48,'stopping':64,'stopped':80}

def instances_xml():
    items=''
    for iid, i in INSTANCES.items():
        items += '<item><instanceId>%s</instanceId><instanceType>%s</instanceType><instanceState><code>%d</code><name>%s</name></instanceState>' % (iid, i['type'], STATE_CODES[i['state']], i['state'])
        items += '<placement><availabilityZone>%s</availabilityZone></placement>' % i['az']
        if i['ip']:
            items += '<ipAddress>%s</ipAddress>' % i['ip']
        items += '<blockDeviceMapping>%s</blockDeviceMapping>' % ''.join('<item><deviceName>%s</deviceName><ebs><volumeId>%s</volumeId><deleteOnTermination>%s</deleteOnTermination></ebs></item>' % (d, v, str(dot).lower()) for d, v, dot in i['volumes'])
        items += '<tagSet><item><key>Name</key><value>%s</value></item></tagSet></item>' % escape(i['name'])
    return '<DescribeInstancesResponse xmlns="%s"><requestId>1</requestId><reservationSet><item><reservationId>r-1</reservationId><instancesSet>%s</instancesSet></item></reservationSet></DescribeInstancesResponse>' % (EC2NS, items)

def volumes_xml():
    items=''
    for vid, v in VOLUMES.items():
        att=''.join('<item><volumeId>%s</volumeId><instanceId>%s</instanceId><device>%s</device><status>attached</status></item>' % (vid, i, d) for i, d in v['attached'])
        items += '<item><volumeId>%s</volumeId><size>%d</size><availabilityZone>%s</availabilityZone><status>%s</status><volumeType>gp3</volumeType><encrypted>false</encrypted><attachmentSet>%s</attachmentSet><tagSet><item><key>Name</key><value>%s</value></item></tagSet></item>' % (vid, v['size'], v['az'], v['state'], att, escape(v['name']))
    return '<DescribeVolumesResponse xmlns="%s"><requestId>1</requestId><volumeSet>%s</volumeSet></DescribeVolumesResponse>' % (EC2NS, items)

def keypairs_xml():
    items=''.join('<item><keyPairId>%s</keyPairId><keyName>%s</keyName><keyType>%s</keyType><keyFingerprint>fake:%s</keyFingerprint><publicKey>ssh-%s AAAAfake %s</publicKey></item>' % (kid, escape(k['name']), k['type'], kid, k['type'], escape(k['name'])) for kid, k in KEYPAIRS.items())
    return '<DescribeKeyPairsResponse xmlns="%s"><requestId>1</requestId><keySet>%s</keySet></DescribeKeyPairsResponse>' % (EC2NS, items)

def ec2_error(code, msg):
    return 400, '<Response><Errors><Error><Code>%s</Code><Message>%s</Message></Error></Errors><RequestID>1</RequestID></Response>' % (code, escape(msg))

def ec2(params):
    """Returns (status, body) for an EC2 request. State changes take effect at
    once (no pending/stopping), so a refresh shows the result."""
    action = params.get('Action', [''])[0]
    get = lambda k: params.get(k, [None])[0]
    if action in ('StartInstances','StopInstances','RebootInstances','TerminateInstances'):
        iid = get('InstanceId.1')
        if iid not in INSTANCES:
            return ec2_error('InvalidInstanceID.NotFound', 'The instance ID %r does not exist' % iid)
        i = INSTANCES[iid]
        if i['state'] == 'terminated':
            return ec2_error('IncorrectInstanceState', 'The instance %r is terminated' % iid)
        if action == 'StartInstances': i['state'] = 'running'
        elif action == 'StopInstances': i['state'] = 'stopped'
        elif action == 'TerminateInstances':
            i['state'] = 'terminated'
            for d, vid, dot in i['volumes']:
                v = VOLUMES.get(vid)
                if v is None: continue
                v['attached'] = [a for a in v['attached'] if a[0] != iid]
                if dot: del VOLUMES[vid]
                elif not v['attached']: v['state'] = 'available'
            i['volumes'] = []
    elif action in ('AttachVolume','DetachVolume','DeleteVolume'):
        vid = get('VolumeId')
        if vid not in VOLUMES:
            return ec2_error('InvalidVolume.NotFound', 'The volume %r does not exist' % vid)
        v = VOLUMES[vid]
        if action == 'DeleteVolume':
            if v['attached']:
                return ec2_error('VolumeInUse', 'Volume %s is currently attached' % vid)
            del VOLUMES[vid]
        elif action == 'AttachVolume':
            iid, dev = get('InstanceId'), get('Device')
            if v['attached']:
                return ec2_error('VolumeInUse', 'Volume %s is already attached' % vid)
            if iid not in INSTANCES or INSTANCES[iid]['az'] != v['az']:
                return ec2_error('InvalidVolume.ZoneMismatch', 'Volume and instance are not in the same zone')
            v['attached'] = [(iid, dev)]; v['state'] = 'in-use'
            INSTANCES[iid]['volumes'].append((dev, vid, False))
        else:
            iid = get('InstanceId')
            v['attached'] = [a for a in v['attached'] if a[0] != iid]
            if not v['attached']: v['state'] = 'available'
            if iid in INSTANCES:
                INSTANCES[iid]['volumes'] = [m for m in INSTANCES[iid]['volumes'] if m[1] != vid]
    elif action == 'DescribeKeyPairs':
        return 200, keypairs_xml()
    elif action in ('CreateKeyPair','ImportKeyPair'):
        name = get('KeyName')
        if any(k['name'] == name for k in KEYPAIRS.values()):
            return ec2_error('InvalidKeyPair.Duplicate', 'The keypair already exists')
        kid = 'key-%04d' % len(KEYPAIRS)
        KEYPAIRS[kid] = {'name':name,'type':get('KeyType') or 'rsa'}
        if action == 'CreateKeyPair':
            return 200, '<CreateKeyPairResponse xmlns="%s"><requestId>1</requestId><keyName>%s</keyName><keyPairId>%s</keyPairId><keyMaterial>%s</keyMaterial></CreateKeyPairResponse>' % (EC2NS, escape(name), kid, FAKE_PRIVATE_KEY)
    elif action == 'DeleteKeyPair':
        KEYPAIRS.pop(get('KeyPairId'), None)
    elif action == 'DescribeVolumes':
        return 200, volumes_xml()
    else:
        return 200, instances_xml()
    return 200, '<%sResponse xmlns="%s"><requestId>1</requestId><return>true</return></%sResponse>' % (action, EC2NS, action)

IAMNS='https://iam.amazonaws.com/doc/2010-05-08/'
# user name -> its console login profile and what blocks deleting it
USERS={
    'alice': {'id':'AIDAALICE','login':{'reset':False},'keys':['AKIAALICE1'],'mfa':['arn:aws:iam::123456789012:mfa/alice'],
              'inline':['s3-read'],'attached':['arn:aws:iam::aws:policy/ReadOnlyAccess'],'groups':['devs']},
    'bob': {'id':'AIDABOB','login':None,'keys':[],'mfa':[],'inline':[],'attached':[],'groups':[]},
}

def iam_error(status, code, msg):
    return status, '<ErrorResponse xmlns="%s"><Error><Type>Sender</Type><Code>%s</Code><Message>%s</Message></Error><RequestId>1</RequestId></ErrorResponse>' % (IAMNS, code, escape(msg))

def iam(params):
    """Returns (status, body) for an IAM request."""
    action = params.get('Action', [''])[0]
    get = lambda k: params.get(k, [None])[0]
    def ok(result=''):
        return 200, '<%sResponse xmlns="%s"><%sResult>%s</%sResult><ResponseMetadata><RequestId>1</RequestId></ResponseMetadata></%sResponse>' % (action, IAMNS, action, result, action, action)
    members = lambda tag, items: '<%s>%s</%s><IsTruncated>false</IsTruncated>' % (tag, ''.join('<member>%s</member>' % i for i in items), tag)
    if action == 'ListUsers':
        return ok(members('Users', ['<UserName>%s</UserName><UserId>%s</UserId><Arn>arn:aws:iam::123456789012:user/%s</Arn><Path>/</Path><CreateDate>2026-01-01T00:00:00Z</CreateDate>' % (n, u['id'], n) for n, u in USERS.items()]))
    if action == 'ListAccountAliases':
        return ok(members('AccountAliases', ['fake']))
    name = get('UserName')
    if name is not None and name not in USERS:
        return iam_error(404, 'NoSuchEntity', 'The user with name %s cannot be found.' % name)
    u = USERS.get(name)
    if action == 'GetLoginProfile':
        if u['login'] is None:
            return iam_error(404, 'NoSuchEntity', 'Login Profile for User %s cannot be found.' % name)
        return ok('<LoginProfile><UserName>%s</UserName><CreateDate>2026-01-01T00:00:00Z</CreateDate><PasswordResetRequired>%s</PasswordResetRequired></LoginProfile>' % (name, str(u['login']['reset']).lower()))
    if action == 'CreateLoginProfile':
        if u['login'] is not None:
            return iam_error(409, 'EntityAlreadyExists', 'Login Profile for user %s already exists.' % name)
        u['login'] = {'reset': get('PasswordResetRequired') == 'true'}
        return ok('<LoginProfile><UserName>%s</UserName><CreateDate>2026-01-01T00:00:00Z</CreateDate></LoginProfile>' % name)
    if action in ('UpdateLoginProfile', 'DeleteLoginProfile'):
        if u['login'] is None:
            return iam_error(404, 'NoSuchEntity', 'Login Profile for User %s cannot be found.' % name)
        if action == 'DeleteLoginProfile': u['login'] = None
        elif get('PasswordResetRequired') is not None: u['login']['reset'] = get('PasswordResetRequired') == 'true'
        return ok()
    if action == 'ListAccessKeys':
        return ok(members('AccessKeyMetadata', ['<UserName>%s</UserName><AccessKeyId>%s</AccessKeyId><Status>Active</Status>' % (name, k) for k in u['keys']]))
    if action == 'ListMFADevices':
        return ok(members('MFADevices', ['<UserName>%s</UserName><SerialNumber>%s</SerialNumber><EnableDate>2026-01-01T00:00:00Z</EnableDate>' % (name, m) for m in u['mfa']]))
    if action == 'ListUserPolicies':
        return ok(members('PolicyNames', u['inline']))
    if action == 'ListAttachedUserPolicies':
        return ok(members('AttachedPolicies', ['<PolicyArn>%s</PolicyArn><PolicyName>%s</PolicyName>' % (a, a.split('/')[-1]) for a in u['attached']]))
    if action == 'ListGroupsForUser':
        return ok(members('Groups', ['<GroupName>%s</GroupName><GroupId>AGPA%s</GroupId><Arn>arn:aws:iam::123456789012:group/%s</Arn><Path>/</Path><CreateDate>2026-01-01T00:00:00Z</CreateDate>' % (g, g.upper(), g) for g in u['groups']]))
    if action == 'ListSigningCertificates':
        return ok(members('Certificates', []))
    if action == 'ListSSHPublicKeys':
        return ok(members('SSHPublicKeys', []))
    if action == 'ListServiceSpecificCredentials':
        return ok('<ServiceSpecificCredentials></ServiceSpecificCredentials>')
    removals = {'DeleteAccessKey':('keys','AccessKeyId'), 'DeactivateMFADevice':('mfa','SerialNumber'), 'DeleteUserPolicy':('inline','PolicyName'),
                'DetachUserPolicy':('attached','PolicyArn'), 'RemoveUserFromGroup':('groups','GroupName')}
    if action in removals:
        field, param = removals[action]
        if get(param) not in u[field]:
            return iam_error(404, 'NoSuchEntity', '%s %s not found for user %s' % (param, get(param), name))
        u[field].remove(get(param))
        return ok()
    if action == 'DeleteVirtualMFADevice':
        return ok()
    if action == 'DeleteUser':
        if u['login'] is not None or any(u[f] for f in ('keys','mfa','inline','attached','groups')):
            return iam_error(409, 'DeleteConflict', 'Cannot delete entity, must remove dependent entities first.')
        del USERS[name]
        return ok()
    return iam_error(400, 'InvalidAction', 'fake IAM does not support %s' % action)

NS='https://route53.amazonaws.com/doc/2013-04-01/'
# (name, type, set identifier) -> {'ttl': int, 'values': [str]}
RECORDS={
    ('example.com.','NS',None): {'ttl':172800,'values':['ns-1.example.net.','ns-2.example.net.']},
    ('example.com.','SOA',None): {'ttl':900,'values':['ns-1.example.net. admin.example.com. 1 7200 900 1209600 86400']},
    ('example.com.','TXT',None): {'ttl':300,'values':['"v=spf1 -all"']},
    ('www.example.com.','A',None): {'ttl':300,'values':['10.0.0.1','10.0.0.2']},
    ('mail.example.com.','MX',None): {'ttl':3600,'values':['10 mx1.example.com.']},
}

def record_xml(key, r):
    name, typ, sid = key
    s = '<ResourceRecordSet><Name>%s</Name><Type>%s</Type>' % (escape(name), typ)
    if sid is not None:
        s += '<SetIdentifier>%s</SetIdentifier>' % escape(sid)
    s += '<TTL>%d</TTL><ResourceRecords>' % r['ttl']
    s += ''.join('<ResourceRecord><Value>%s</Value></ResourceRecord>' % escape(v) for v in r['values'])
    return s + '</ResourceRecords></ResourceRecordSet>'

def apply_changes(body):
    """Applies a change batch all or nothing; returns an error message or None."""
    new = dict(RECORDS)
    for change in ET.fromstring(body).iter('{%s}Change' % NS):
        rrs = change.find('{%s}ResourceRecordSet' % NS)
        get = lambda tag: rrs.findtext('{%s}%s' % (NS, tag))
        name = get('Name')
        key = (name if name.endswith('.') else name + '.', get('Type'), get('SetIdentifier'))
        r = {'ttl': int(get('TTL') or 0), 'values': [v.text for v in rrs.iter('{%s}Value' % NS)]}
        action = change.findtext('{%s}Action' % NS)
        if action == 'DELETE':
            if new.get(key) != r:
                return 'Tried to delete resource record set [name=%s, type=%s] but it was not found or the values do not match' % key[:2]
            del new[key]
        elif action == 'CREATE':
            if key in new:
                return 'Tried to create resource record set [name=%s, type=%s] but it already exists' % key[:2]
            new[key] = r
        else:
            new[key] = r
    RECORDS.clear(); RECORDS.update(new)
    return None

def route53(method, path, body):
    """Returns (status, body) for a Route 53 request, or None for other services."""
    if path == '/2013-04-01/hostedzone':
        return 200, '<ListHostedZonesResponse xmlns="%s"><HostedZones><HostedZone><Id>/hostedzone/Z1</Id><Name>example.com.</Name><CallerReference>1</CallerReference><Config><Comment>fake zone</Comment><PrivateZone>false</PrivateZone></Config><ResourceRecordSetCount>%d</ResourceRecordSetCount></HostedZone></HostedZones><IsTruncated>false</IsTruncated><MaxItems>100</MaxItems></ListHostedZonesResponse>' % (NS, len(RECORDS))
    if not re.fullmatch(r'/2013-04-01/hostedzone/Z1/rrset', path):
        return None
    if method == 'GET':
        keys = sorted(RECORDS, key=lambda k: (k[0].split('.')[::-1], k[1], k[2] or ''))
        items = ''.join(record_xml(k, RECORDS[k]) for k in keys)
        return 200, '<ListResourceRecordSetsResponse xmlns="%s"><ResourceRecordSets>%s</ResourceRecordSets><IsTruncated>false</IsTruncated><MaxItems>300</MaxItems></ListResourceRecordSetsResponse>' % (NS, items)
    err = apply_changes(body)
    if err:
        return 400, '<ErrorResponse xmlns="%s"><Error><Type>Sender</Type><Code>InvalidChangeBatch</Code><Message>%s</Message></Error><RequestId>1</RequestId></ErrorResponse>' % (NS, escape(err))
    return 200, '<ChangeResourceRecordSetsResponse xmlns="%s"><ChangeInfo><Id>/change/C1</Id><Status>PENDING</Status><SubmittedAt>2026-01-01T00:00:00Z</SubmittedAt></ChangeInfo></ChangeResourceRecordSetsResponse>' % NS

class H(http.server.BaseHTTPRequestHandler):
    def do_POST(self):
        body = self.rfile.read(int(self.headers.get('Content-Length',0)))
        params = urllib.parse.parse_qs(body.decode())
        if params.get('Version') == ['2010-05-08']:
            status, out = iam(params)
        else:
            status, out = route53(self.command, self.path.split('?')[0].rstrip('/'), body) or ec2(params)
        if isinstance(out, str): out = out.encode()
        self.send_response(status); self.send_header('Content-Type','text/xml'); self.send_header('Content-Length',str(len(out))); self.end_headers(); self.wfile.write(out)
    do_GET=do_POST
    def log_message(self,*a): pass
http.server.HTTPServer(('127.0.0.1',int(sys.argv[1]) if len(sys.argv)>1 else 18555),H).serve_forever()
