-- Cleanup of go-taas simulation test data created by this session.
-- Deletes ONLY the 10 simulated department orgs + the @go-taas.com users.
BEGIN;

-- 1. api_keys belonging to our orgs or our users
DELETE FROM api_keys
 WHERE organization_id IN (SELECT id FROM organizations
                            WHERE display_name IN
                            ('研发中心-平台工程部','研发中心-大模型算法部','研发中心-应用业务部',
                             '研发中心-前端工程部','质量中心-测试与质保部','质量中心-数据与标注部',
                             '产品与设计中心','运维中心-基础设施与SRE','市场与运营部','综合与人力部'))
    OR owner_user_id IN (SELECT id FROM users WHERE email LIKE '%@go-taas.com');

-- 2. project_members for our projects
DELETE FROM project_members
 WHERE project_id IN (SELECT id FROM projects WHERE organization_id IN
                        (SELECT id FROM organizations WHERE display_name IN
                         ('研发中心-平台工程部','研发中心-大模型算法部','研发中心-应用业务部',
                          '研发中心-前端工程部','质量中心-测试与质保部','质量中心-数据与标注部',
                          '产品与设计中心','运维中心-基础设施与SRE','市场与运营部','综合与人力部')))
    OR user_id IN (SELECT id FROM users WHERE email LIKE '%@go-taas.com');

-- 3. projects in our orgs
DELETE FROM projects WHERE organization_id IN
    (SELECT id FROM organizations WHERE display_name IN
     ('研发中心-平台工程部','研发中心-大模型算法部','研发中心-应用业务部',
      '研发中心-前端工程部','质量中心-测试与质保部','质量中心-数据与标注部',
      '产品与设计中心','运维中心-基础设施与SRE','市场与运营部','综合与人力部'));

-- 4. org memberships for our orgs / users
DELETE FROM org_members WHERE organization_id IN
    (SELECT id FROM organizations WHERE display_name IN
     ('研发中心-平台工程部','研发中心-大模型算法部','研发中心-应用业务部',
      '研发中心-前端工程部','质量中心-测试与质保部','质量中心-数据与标注部',
      '产品与设计中心','运维中心-基础设施与SRE','市场与运营部','综合与人力部'))
    OR user_id IN (SELECT id FROM users WHERE email LIKE '%@go-taas.com');

-- 5. our users (all @go-taas.com)
DELETE FROM users WHERE email LIKE '%@go-taas.com';

-- 6. our organizations
DELETE FROM organizations WHERE display_name IN
    ('研发中心-平台工程部','研发中心-大模型算法部','研发中心-应用业务部',
     '研发中心-前端工程部','质量中心-测试与质保部','质量中心-数据与标注部',
     '产品与设计中心','运维中心-基础设施与SRE','市场与运营部','综合与人力部');

COMMIT;