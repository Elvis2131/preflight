import { describe, expect, it } from "vitest";
import { pagesWords, pageWords, providerOf } from "./sourcePages";

const aws = "https://docs.aws.amazon.com/lambda/latest/dg/with-sqs.html", azure = "https://learn.microsoft.com/en-us/azure/dns/dns-alias", other = "https://registry.terraform.io/x";

describe("whose page a link leads to", () => {
  it("is read from the address, never assumed to be AWS", () => {
    expect([aws, azure, other, "not an address"].map(pageWords)).toEqual(["AWS page", "Azure page", "Source page", "Source page"]);
    expect(providerOf("https://amazon.com.example.test/")).toBeUndefined();
  });
  it("is said once for a list from one provider", () => {
    expect(pagesWords([{ url: aws }, { url: aws }])).toBe("AWS pages (2)");
    expect(pagesWords([{ url: azure }])).toBe("Azure pages (1)");
    expect(pagesWords([{ url: aws }, { url: other }])).toBe("Pages (2)");
    expect(pagesWords([{ url: other }])).toBe("Pages (1)");
  });
});
