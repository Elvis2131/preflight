package generate

// sendsToDefaultBus are the services whose own events reach the default bus of the account and no other, each with the page of
// docs.aws.amazon.com that says that the service sends them to EventBridge. "When an AWS service in your account sends an event to
// EventBridge, it goes to your account’s default event bus." (Amazon EventBridge User Guide, eb-events.html) The pages of the Events
// Reference (events-ref-*) all have the same words: "Amazon S3 sends service events directly to EventBridge". SES and AppConfig ask
// for a bus, and take only this one. (all fetched 2026-12-27)
//
// A service is not here when it can reach a bus by its name: because it runs code of the person, because it calls EventBridge itself
// (API Gateway, AppSync, Step Functions), or because a pipe, a connector or a partner source brings its records there (DynamoDB, SQS,
// Kinesis, MSK, AppFlow). Nor is one of which only CloudTrail reports something, or whose pages leave open what sends there and how.
var sendsToDefaultBus = map[string]string{
	"aws_acm_certificate":                             "eventbridge/latest/ref/events-ref-acm.html",
	"aws_acmpca_certificate_authority":                "eventbridge/latest/ref/events-ref-acm-pca.html",
	"aws_db_instance":                                 "eventbridge/latest/ref/events-ref-rds.html",
	"aws_directory_service_directory":                 "eventbridge/latest/ref/events-ref-ds.html",
	"aws_ecr_repository":                              "eventbridge/latest/ref/events-ref-ecr.html",
	"aws_kms_key":                                     "eventbridge/latest/ref/events-ref-kms.html",
	"aws_opensearch_domain":                           "eventbridge/latest/ref/events-ref-es.html",
	"aws_ram_resource_share":                          "eventbridge/latest/ref/events-ref-ram.html",
	"aws_rds_cluster":                                 "eventbridge/latest/ref/events-ref-rds.html",
	"aws_redshift_cluster":                            "eventbridge/latest/ref/events-ref-redshift-data.html",
	"aws_route53_resolver_endpoint":                   "eventbridge/latest/ref/events-ref-route53resolver.html",
	"aws_s3_bucket":                                   "eventbridge/latest/ref/events-ref-s3.html",
	"aws_secretsmanager_secret":                       "secretsmanager/latest/userguide/secret-event-notifications.html",
	"aws_service:account-management":                  "eventbridge/latest/ref/events-ref-account.html",
	"aws_service:appconfig":                           "appconfig/latest/userguide/working-with-appconfig-extensions-about-predefined-notification-eventbridge.html",
	"aws_service:application-recovery-controller-arc": "eventbridge/latest/ref/events-ref-arc-zonal-shift.html",
	"aws_service:artifact":                            "eventbridge/latest/ref/events-ref-artifact.html",
	"aws_service:audit-manager":                       "eventbridge/latest/ref/events-ref-auditmanager.html",
	"aws_service:b2b-data-interchange":                "eventbridge/latest/ref/events-ref-b2bi.html",
	"aws_service:backup":                              "eventbridge/latest/ref/events-ref-backup.html",
	"aws_service:bedrock":                             "eventbridge/latest/ref/events-ref-bedrock.html",
	"aws_service:billing-and-cost-management":         "eventbridge/latest/ref/events-ref-ce.html",
	"aws_service:chime-sdk":                           "chime-sdk/latest/dg/mtgs-sdk-notifications.html",
	"aws_service:clean-rooms":                         "eventbridge/latest/ref/events-ref-cleanrooms.html",
	"aws_service:cloudformation":                      "eventbridge/latest/ref/events-ref-cloudformation.html",
	"aws_service:cloudwatch":                          "eventbridge/latest/ref/events-ref-cloudwatch.html",
	"aws_service:codeartifact":                        "eventbridge/latest/ref/events-ref-codeartifact.html",
	"aws_service:codedeploy":                          "eventbridge/latest/ref/events-ref-codedeploy.html",
	"aws_service:codeguru":                            "eventbridge/latest/ref/events-ref-codeguru-profiler.html",
	"aws_service:config":                              "eventbridge/latest/ref/events-ref-config.html",
	"aws_service:connect-customer":                    "eventbridge/latest/ref/events-ref-connect.html",
	"aws_service:control-tower":                       "eventbridge/latest/ref/events-ref-controltower.html",
	"aws_service:data-exchange":                       "eventbridge/latest/ref/events-ref-dataexchange.html",
	"aws_service:data-lifecycle-manager":              "eventbridge/latest/ref/events-ref-dlm.html",
	"aws_service:database-migration-service":          "eventbridge/latest/ref/events-ref-dms.html",
	"aws_service:datasync":                            "eventbridge/latest/ref/events-ref-datasync.html",
	"aws_service:datazone":                            "eventbridge/latest/ref/events-ref-datazone.html",
	"aws_service:devops-agent":                        "devopsagent/latest/userguide/configuring-integrations-and-knowledge-integrating-devops-agent-into-event-driven-applications-using-amazon-eventbridge-index.html",
	"aws_service:devops-guru":                         "eventbridge/latest/ref/events-ref-devops-guru.html",
	"aws_service:elastic-block-store":                 "ebs/latest/userguide/ebs-cloud-watch-events.html",
	"aws_service:elastic-disaster-recovery":           "eventbridge/latest/ref/events-ref-drs.html",
	"aws_service:elemental-mediaconnect":              "eventbridge/latest/ref/events-ref-mediaconnect.html",
	"aws_service:elemental-mediaconvert":              "eventbridge/latest/ref/events-ref-mediaconvert.html",
	"aws_service:elemental-medialive":                 "eventbridge/latest/ref/events-ref-medialive.html",
	"aws_service:elemental-mediapackage":              "eventbridge/latest/ref/events-ref-mediapackage.html",
	"aws_service:end-user-messaging-sms":              "eventbridge/latest/ref/events-ref-sms-voice.html",
	"aws_service:end-user-messaging-social":           "eventbridge/latest/ref/events-ref-social-messaging.html",
	"aws_service:fault-injection-service":             "eventbridge/latest/ref/events-ref-fis.html",
	"aws_service:forecast":                            "eventbridge/latest/ref/events-ref-forecast.html",
	"aws_service:fraud-detector":                      "eventbridge/latest/ref/events-ref-frauddetector.html",
	"aws_service:ground-station":                      "eventbridge/latest/ref/events-ref-groundstation.html",
	"aws_service:guardduty":                           "eventbridge/latest/ref/events-ref-guardduty.html",
	"aws_service:health":                              "eventbridge/latest/ref/events-ref-health.html",
	"aws_service:healthimaging":                       "eventbridge/latest/ref/events-ref-medical-imaging.html",
	"aws_service:inspector":                           "eventbridge/latest/ref/events-ref-inspector2.html",
	"aws_service:interactive-video-service":           "eventbridge/latest/ref/events-ref-ivs.html",
	"aws_service:kendra":                              "eventbridge/latest/ref/events-ref-kendra.html",
	"aws_service:license-manager":                     "eventbridge/latest/ref/events-ref-license-manager.html",
	"aws_service:location-service":                    "eventbridge/latest/ref/events-ref-geo.html",
	"aws_service:macie":                               "eventbridge/latest/ref/events-ref-macie.html",
	"aws_service:managed-blockchain":                  "eventbridge/latest/ref/events-ref-managedblockchain.html",
	"aws_service:quick":                               "eventbridge/latest/ref/events-ref-quicksight.html",
	"aws_service:resource-groups":                     "eventbridge/latest/ref/events-ref-resource-groups.html",
	"aws_service:security-hub":                        "eventbridge/latest/ref/events-ref-securityhub.html",
	"aws_service:security-incident-response":          "eventbridge/latest/ref/events-ref-security-ir.html",
	"aws_service:service-quotas":                      "servicequotas/latest/userguide/eventbridge-integration.html",
	"aws_service:signer":                              "eventbridge/latest/ref/events-ref-signer.html",
	"aws_service:simple-email-service":                "ses/latest/APIReference-V2/API_EventBridgeDestination.html",
	"aws_service:simple-workflow-service":             "eventbridge/latest/ref/events-ref-swf.html",
	"aws_service:storage-gateway":                     "eventbridge/latest/ref/events-ref-storagegateway.html",
	"aws_service:tag-editor":                          "eventbridge/latest/ref/events-ref-tag.html",
	"aws_service:textract":                            "textract/latest/dg/insights-running-monitoring.html",
	"aws_service:transcribe":                          "eventbridge/latest/ref/events-ref-transcribe.html",
	"aws_service:transfer-family":                     "eventbridge/latest/ref/events-ref-transfer.html",
	"aws_service:transform-mgn":                       "eventbridge/latest/ref/events-ref-mgn.html",
	"aws_service:translate":                           "eventbridge/latest/ref/events-ref-translate.html",
	"aws_service:trusted-advisor":                     "eventbridge/latest/ref/events-ref-trustedadvisor.html",
	"aws_service:well-architected-tool":               "wellarchitected/latest/userguide/eventbridge.html",
	"aws_service:x-ray":                               "eventbridge/latest/ref/events-ref-xray.html",
	"aws_ssoadmin_permission_set":                     "singlesignon/latest/userguide/event-notifications.html",
}

// onlyOnDefaultBus are the parts that are drawn to send events to a bus and whose events never reach it by themselves.
func (c *structCtx) onlyOnDefaultBus(bus string) []string {
	var from []string
	for _, e := range c.edges {
		if e.To == bus && passesOn(e) && sendsToDefaultBus[c.nodes[e.From].ServiceID] != "" && !contains(from, e.From) {
			from = append(from, e.From)
		}
	}
	return from
}
